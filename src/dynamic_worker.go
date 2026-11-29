package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

// Second-generation worker primitive, deliberately separate from the round
// scheduler. One owner holds the file+hasher. Verify once before launching.
type confirmedDynamicWorker struct {
	span             DynamicSpan
	total            int64
	etag             string
	file             *os.File
	hash             hash.Hash
	confirmed        int64
	progress         atomic.Int64
	networkReceived  *atomic.Int64
	networkActive    *atomic.Int32
	networkValidated *atomic.Bool
}

func openConfirmedDynamicWorker(ctx context.Context, dir string, layout DynamicLayout, index int, seal DynamicPartSeal) (*confirmedDynamicWorker, error) {
	if e := validateDynamicLayout(layout); e != nil {
		return nil, e
	}
	if index < 0 || index >= len(layout.Spans) {
		return nil, errors.New("Invalid dynamic span")
	}
	span := layout.Spans[index]
	if seal.ID != span.ID || seal.Size < 0 || seal.Size > span.End-span.Start+1 {
		return nil, errors.New("Invalid dynamic checkpoint")
	}
	path := dynamicPartPath(dir, span.ID)
	before, e := os.Lstat(path)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	if exists && (!before.Mode().IsRegular() || before.Size() != seal.Size) {
		return nil, errors.New("Dynamic partial differs from its synced checkpoint. Existing data was kept")
	}
	if !exists && seal.Size != 0 {
		return nil, errors.New("Confirmed dynamic prefix is unavailable")
	}
	flags := os.O_RDWR
	if !exists {
		flags |= os.O_CREATE | os.O_EXCL
	}
	file, e := os.OpenFile(path, flags, 0600)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			file.Close()
		}
	}()
	stat, e := file.Stat()
	if e != nil || !stat.Mode().IsRegular() || stat.Size() != seal.Size || (exists && !os.SameFile(before, stat)) {
		return nil, errors.New("Dynamic partial changed while opening")
	}
	h := sha256.New()
	n, e := io.Copy(h, &contextFileReader{ctx, file})
	if e != nil {
		return nil, e
	}
	if n != seal.Size || hex.EncodeToString(h.Sum(nil)) != seal.SHA256 {
		return nil, errors.New("Confirmed dynamic prefix differs from its checkpoint. Original files were kept")
	}
	ok = true
	worker := &confirmedDynamicWorker{span: span, total: layout.Total, etag: layout.ETag, file: file, hash: h, confirmed: seal.Size}
	worker.progress.Store(seal.Size)
	return worker, nil
}
func (w *confirmedDynamicWorker) seal() (DynamicPartSeal, error) {
	if e := w.file.Sync(); e != nil {
		return DynamicPartSeal{}, e
	}
	stat, e := w.file.Stat()
	if e != nil || !stat.Mode().IsRegular() || stat.Size() != w.confirmed {
		return DynamicPartSeal{}, errors.New("Dynamic partial changed while sealing")
	}
	return DynamicPartSeal{w.span.ID, hex.EncodeToString(w.hash.Sum(nil)), w.confirmed}, nil
}
func (w *confirmedDynamicWorker) close() error { return w.file.Close() }
func (w *confirmedDynamicWorker) download(ctx context.Context, client *http.Client, request *http.Request, pace func(context.Context, int) error) (DynamicPartSeal, error) {
	return w.downloadWithCheckpoints(ctx, client, request, pace, nil, 0)
}

// Checkpoint runs on this worker's owner goroutine after Sync. The coordinator
// must persist the full manifest atomically before returning success.
func (w *confirmedDynamicWorker) downloadWithCheckpoints(ctx context.Context, client *http.Client, request *http.Request, pace func(context.Context, int) error, checkpoint func(DynamicPartSeal) error, interval int64) (seal DynamicPartSeal, result error) {
	if interval < 1 {
		interval = 1024 * 1024
	}
	lastCheckpoint := w.confirmed
	lastCheckpointAt := time.Now()
	defer func() {
		var e error
		seal, e = w.seal()
		if e != nil {
			if result != nil {
				result = fmt.Errorf("transfer result: %v; could not sync retained data: %w", result, e)
			} else {
				result = e
			}
		}
	}()
	remaining := w.span.End - w.span.Start + 1 - w.confirmed
	if remaining == 0 {
		return seal, nil
	}
	start := w.span.Start + w.confirmed
	request = request.Clone(ctx)
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, w.span.End))
	request.Header.Set("If-Match", w.etag)
	response, e := client.Do(request)
	if e != nil {
		return seal, proxyRefusalError(e)
	}
	defer response.Body.Close()
	if response.StatusCode != 206 {
		return seal, dynamicHTTPStatusError{Status: response.StatusCode, RetryAfter: response.Header.Get("Retry-After")}
	}
	if response.ContentLength != remaining || response.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", start, w.span.End, w.total) || response.Header.Get("ETag") != w.etag || response.Header.Get("Content-Encoding") != "" {
		return seal, errors.New("Server refused validated dynamic ranges")
	}
	if w.networkActive != nil {
		w.networkActive.Add(1)
		defer w.networkActive.Add(-1)
	}
	if w.networkValidated != nil {
		w.networkValidated.Store(true)
	}
	buffer := make([]byte, 32768)
	for remaining > 0 {
		if e := ctx.Err(); e != nil {
			return seal, e
		}
		want := int64(len(buffer))
		if remaining < want {
			want = remaining
		}
		n, re := response.Body.Read(buffer[:want])
		if n > 0 {
			if w.networkReceived != nil {
				w.networkReceived.Add(int64(n))
			}
			written, we := w.file.Write(buffer[:n])
			if written > 0 {
				w.hash.Write(buffer[:written])
				w.confirmed += int64(written)
				w.progress.Store(w.confirmed)
				remaining -= int64(written)
			}
			if we != nil {
				return seal, we
			}
			if written != n {
				return seal, io.ErrShortWrite
			}
			if pace != nil {
				if e := pace(ctx, n); e != nil {
					return seal, e
				}
			}
			if checkpoint != nil && w.confirmed-lastCheckpoint >= interval && time.Since(lastCheckpointAt) >= time.Second {
				confirmed, e := w.seal()
				if e != nil {
					return seal, e
				}
				if e = checkpoint(confirmed); e != nil {
					return seal, e
				}
				lastCheckpoint = w.confirmed
				lastCheckpointAt = time.Now()
			}

		}
		if re != nil {
			if re == io.EOF && remaining == 0 {
				break
			}
			return seal, re
		}
	}
	var extra [1]byte
	n, e := response.Body.Read(extra[:])
	if n != 0 || e != io.EOF {
		return seal, errors.New("Dynamic range response exceeded its boundary")
	}
	return seal, nil
}

// Preserve source status for explicit retry policy. Range/identity mismatches
// remain distinct and must never be retried as transient network failures.
type dynamicHTTPStatusError struct {
	Status     int
	RetryAfter string
}

func (e dynamicHTTPStatusError) Error() string {
	if e.Status == 407 {
		return errProxyLoginRefused.Error()
	}
	return fmt.Sprintf("Dynamic range server returned HTTP %d", e.Status)
}
func (e dynamicHTTPStatusError) transient() bool {
	return e.Status == 408 || e.Status == 429 || e.Status == 500 || e.Status == 502 || e.Status == 503 || e.Status == 504
}
