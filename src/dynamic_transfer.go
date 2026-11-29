package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

// Standalone experimental engine. No App route calls this yet.
// Commit must durably save the whole layout before returning. Split proposals
// never change part bytes, so a failed commit leaves the old layout resumable.
type DynamicTransfer struct {
	Layout          DynamicLayout
	Workers         int
	MinimumSplit    int64
	Directory       string
	Client          *http.Client
	Request         func(context.Context) (*http.Request, error)
	Commit          func(DynamicLayout) error
	Progress        func(string, int64)
	Pace            func(context.Context, int) error
	Checkpoint      *DynamicSealedLayout
	SealCommit      func(DynamicSealedLayout) error
	MaximumRequests int
	requestCount    *atomic.Int32
	progressLock    *sync.Mutex
}
type dynamicBudgetTransport struct {
	base    http.RoundTripper
	used    *atomic.Int32
	maximum int32
}

func (t dynamicBudgetTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.used.Add(1) > t.maximum {
		return nil, errors.New("Dynamic range request limit reached. Partial data was kept")
	}
	return t.base.RoundTrip(r)
}

type dynamicResult struct {
	index int
	err   error
}

func dynamicPartPath(dir, id string) string { return filepath.Join(dir, ".sail-dynamic-"+id+".part") }
func dynamicPartSizes(dir string, layout DynamicLayout) ([]int64, error) {
	if e := validateDynamicLayout(layout); e != nil {
		return nil, e
	}
	sizes := make([]int64, len(layout.Spans))
	for i, s := range layout.Spans {
		st, e := os.Lstat(dynamicPartPath(dir, s.ID))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > s.End-s.Start+1 {
			return nil, errors.New("Dynamic range partial file is invalid")
		}
		sizes[i] = st.Size()
	}
	return sizes, nil
}
func runDynamicTransfer(ctx context.Context, c DynamicTransfer) (DynamicLayout, error) {
	if c.Checkpoint != nil && len(c.Checkpoint.RetryCounts) > 0 {
		return c.Layout, errors.New("Retry-tracked checkpoints require the confirmed scheduler")
	}
	if c.Workers < 1 || c.Workers > 32 || c.MinimumSplit < 1 || c.Client == nil || c.Request == nil || (c.Commit == nil && c.SealCommit == nil) {
		return c.Layout, errors.New("Invalid dynamic transfer configuration")
	}
	if c.MaximumRequests == 0 {
		c.MaximumRequests = 256
	}
	if c.MaximumRequests < 1 || c.MaximumRequests > 4096 {
		return c.Layout, errors.New("Invalid dynamic request limit")
	}
	c.requestCount = &atomic.Int32{}
	c.progressLock = &sync.Mutex{}
	if transport, ok := c.Client.Transport.(*http.Transport); ok {
		clone := transport.Clone()
		clone.MaxConnsPerHost = c.Workers
		clone.MaxIdleConns = c.Workers
		clone.MaxIdleConnsPerHost = c.Workers
		client := *c.Client
		client.Transport = clone
		c.Client = &client
		defer clone.CloseIdleConnections()
	} else if c.Client.Transport == nil {
		clone := http.DefaultTransport.(*http.Transport).Clone()
		clone.MaxConnsPerHost = c.Workers
		clone.MaxIdleConnsPerHost = c.Workers
		client := *c.Client
		client.Transport = clone
		c.Client = &client
		defer clone.CloseIdleConnections()
	} else {
		return c.Layout, errors.New("Dynamic transfers require a bounded HTTP transport")
	}
	countedClient := *c.Client
	countedClient.Transport = dynamicBudgetTransport{c.Client.Transport, c.requestCount, int32(c.MaximumRequests)}
	c.Client = &countedClient
	layout := cloneDynamicLayout(c.Layout)
	if e := validateDynamicLayout(layout); e != nil {
		return layout, e
	}
	if e := os.MkdirAll(c.Directory, 0700); e != nil {
		return layout, e
	}
	if c.Checkpoint != nil {
		if settingsToken(c.Checkpoint.Layout) != settingsToken(layout) {
			return layout, errors.New("Dynamic checkpoint layout differs")
		}
		if e := verifyDynamicSeals(ctx, c.Directory, *c.Checkpoint); e != nil {
			return layout, e
		}
	}

	for {
		sizes, e := dynamicPartSizes(c.Directory, layout)
		if e != nil {
			return layout, e
		}
		waiting := []int{}
		for i, s := range layout.Spans {
			if sizes[i] < s.End-s.Start+1 {
				waiting = append(waiting, i)
			}
		}
		if len(waiting) == 0 {
			return layout, nil
		}
		if e := ctx.Err(); e != nil {
			return layout, e
		}
		round, cancel := context.WithCancel(ctx)
		results := make(chan dynamicResult, c.Workers)
		active := map[int]context.CancelFunc{}
		next := 0
		launch := func(i int) {
			workerCtx, stop := context.WithCancel(round)
			active[i] = stop
			go func() {
				defer stop()
				results <- dynamicResult{i, downloadDynamicSpan(workerCtx, c, layout, i, sizes[i])}
			}()
		}
		for next < len(waiting) && len(active) < c.Workers {
			launch(waiting[next])
			next++
		}
		splitIndex := -1
		var first error
		for len(active) > 0 {
			result := <-results
			delete(active, result.index)
			if result.err != nil && !(result.index == splitIndex && errors.Is(result.err, context.Canceled)) {
				first = result.err
				cancel()
				break
			}
			if next < len(waiting) {
				launch(waiting[next])
				next++
				continue
			}
			// Cancel only the selected slow span. Other workers finish their
			// current spans, avoiding discarded requests to unrelated ranges.
			if splitIndex < 0 && len(active) > 0 && len(layout.Spans) <= dynamicMaxSpans-2 && int(c.requestCount.Load())+2*(len(layout.Spans)+2) < c.MaximumRequests {
				candidate := -1
				var largest int64
				for i := range active {
					span := layout.Spans[i]
					completed := int64(0)
					if st, e := os.Lstat(dynamicPartPath(c.Directory, span.ID)); e == nil && st.Mode().IsRegular() {
						completed = st.Size()
					}
					remaining := span.End - span.Start + 1 - completed
					if remaining/2 >= c.MinimumSplit && remaining > largest {
						candidate = i
						largest = remaining
					}
				}
				if candidate >= 0 {
					splitIndex = candidate
					active[candidate]()
				}
			}
		}
		cancel()
		for range active {
			r := <-results
			if first == nil && r.err != nil && !errors.Is(r.err, context.Canceled) {
				first = r.err
			}
		}
		if e := ctx.Err(); e != nil {
			return layout, e
		}
		if first != nil {
			return layout, first
		}
		if splitIndex >= 0 {
			sizes, e = dynamicPartSizes(c.Directory, layout)
			if e != nil {
				return layout, e
			}
			best := -1
			span := layout.Spans[splitIndex]
			if (span.End-span.Start+1-sizes[splitIndex])/2 >= c.MinimumSplit {
				best = splitIndex
			}
			if best >= 0 {
				proposal, e := splitDynamicSpan(layout, best, sizes[best], c.MinimumSplit)
				if e != nil {
					return layout, e
				}
				if c.SealCommit != nil {
					sealed, e := sealDynamicParts(ctx, c.Directory, proposal)
					if e != nil {
						return layout, e
					}
					if e = c.SealCommit(sealed); e != nil {
						return layout, e
					}
				} else if e = c.Commit(cloneDynamicLayout(proposal)); e != nil {
					return layout, e
				}
				layout = proposal
			}
		}
	}
}
func downloadDynamicSpan(ctx context.Context, c DynamicTransfer, layout DynamicLayout, index int, done int64) (result error) {
	span := layout.Spans[index]
	start := span.Start + done

	request, e := c.Request(ctx)
	if e != nil {
		return e
	}
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, span.End))
	request.Header.Set("If-Match", layout.ETag)
	response, e := c.Client.Do(request)
	if e != nil {
		return proxyRefusalError(e)
	}
	defer response.Body.Close()
	if response.StatusCode == 407 {
		return errProxyLoginRefused
	}
	expected := fmt.Sprintf("bytes %d-%d/%d", start, span.End, layout.Total)
	if response.StatusCode != 206 || response.Header.Get("Content-Range") != expected || response.Header.Get("ETag") != layout.ETag || response.Header.Get("Content-Encoding") != "" || response.ContentLength != span.End-start+1 {
		return fmt.Errorf("Server refused validated dynamic ranges: HTTP%d range=%q length=%d expected=%q length=%d", response.StatusCode, response.Header.Get("Content-Range"), response.ContentLength, expected, span.End-start+1)
	}
	path := dynamicPartPath(c.Directory, span.ID)
	file, e := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return e
	}
	defer func() {
		syncError := file.Sync()
		closeError := file.Close()
		if syncError != nil {
			result = syncError
		} else if result == nil {
			result = syncError
			if result == nil {
				result = closeError
			}
		}
	}()
	st, e := file.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != done {
		return errors.New("Dynamic range partial file changed")
	}
	remaining := span.End - start + 1
	buffer := make([]byte, 32768)
	for remaining > 0 {
		if e = ctx.Err(); e != nil {
			return e
		}
		want := int64(len(buffer))
		if remaining < want {
			want = remaining
		}
		n, re := response.Body.Read(buffer[:want])
		if n > 0 {
			written, we := file.Write(buffer[:n])
			if we != nil {
				return we
			}
			if written != n {
				return io.ErrShortWrite
			}
			remaining -= int64(n)
			if c.Progress != nil {
				c.progressLock.Lock()
				c.Progress(span.ID, int64(n))
				c.progressLock.Unlock()
			}
			if c.Pace != nil {
				if e := c.Pace(ctx, n); e != nil {
					return e
				}
			}
		}
		if re != nil {
			if remaining == 0 && re == io.EOF {
				break
			}
			return re
		}
	}
	var extra [1]byte
	n, e := response.Body.Read(extra[:])
	if n != 0 || e != io.EOF {
		return errors.New("Dynamic range response exceeded its boundary")
	}
	return nil
}
func assembleDynamicTransfer(ctx context.Context, dir, target string, layout DynamicLayout) (result error) {
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		return e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	return assembleOwnedDynamicTransfer(ctx, dir, target, layout)
}
func assembleOwnedDynamicTransfer(ctx context.Context, dir, target string, layout DynamicLayout) error {
	sizes, e := dynamicPartSizes(dir, layout)
	if e != nil {
		return e
	}
	for i, s := range layout.Spans {
		if sizes[i] != s.End-s.Start+1 {
			return errors.New("Dynamic range is incomplete")
		}
	}
	out, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(target)
		}
	}()
	for i, s := range layout.Spans {
		in, e := os.Open(dynamicPartPath(dir, s.ID))
		if e != nil {
			return e
		}
		n, e := io.Copy(out, &contextFileReader{ctx, in})
		in.Close()
		if e != nil {
			return e
		}
		if n != sizes[i] {
			return errors.New("Dynamic range partial file changed")
		}
	}
	if e = out.Sync(); e != nil {
		return e
	}
	if e = out.Close(); e != nil {
		return e
	}
	ok = true
	return nil
}
