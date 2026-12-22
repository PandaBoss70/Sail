package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errRangeUnsupported = errors.New("server does not support safe parallel ranges")

func transferClient() *http.Client { return transferClientForProxy(DownloadProxy{}) }

// Parallel ranges require a known size, advertised ranges, and a strong ETag.
// Each range has its own durable file; only verified, exact-length ranges are assembled.
func (a *App) parallel(ctx context.Context, j *Job) (bool, error) {
	if j.PortablePublicOnly {
		return false, nil
	}
	a.mu.Lock()
	referrer := j.Referrer
	userAgent := j.UserAgent
	proxy := j.Proxy
	a.mu.Unlock()
	client := a.downloadClientForProxy(proxy, j)
	defer client.CloseIdleConnections()
	req, e := http.NewRequestWithContext(ctx, "HEAD", j.URL, nil)
	if e != nil {
		return false, nil
	}
	setDownloadReferrer(req, referrer)
	setDownloadUserAgent(req, userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	resp, e := client.Do(req)
	if e == nil {
		resp.Body.Close()
	}
	if e == nil && resp.StatusCode == 200 && nonIdentityContentEncoding(resp) {
		// The advertised length is the compressed length, not the file's. One stream
		// decides: it refuses a compressed body with a clear error.
		return false, nil
	}
	if e != nil || resp.StatusCode != 200 || resp.ContentLength < 0 {
		// Many servers refuse HEAD (405/403/501). Ask for the first byte instead; a 206 reply names the full size.
		probe, pe := http.NewRequestWithContext(ctx, "GET", j.URL, nil)
		if pe != nil {
			return false, nil
		}
		setDownloadReferrer(probe, referrer)
		setDownloadUserAgent(probe, userAgent)
		probe.Header.Set("Accept-Encoding", "identity")
		probe.Header.Set("Range", "bytes=0-0")
		pr, pe := client.Do(probe)
		if pe != nil {
			return false, nil
		}
		io.CopyN(io.Discard, pr.Body, 2)
		pr.Body.Close()
		var rs, re, rt int64
		if pr.StatusCode != 206 || pr.Request == nil || nonIdentityContentEncoding(pr) {
			return false, nil
		}
		if _, se := fmt.Sscanf(pr.Header.Get("Content-Range"), "bytes %d-%d/%d", &rs, &re, &rt); se != nil || rs != 0 || re != 0 || rt <= 0 {
			return false, nil
		}
		pr.Header.Set("Accept-Ranges", "bytes")
		pr.StatusCode = 200
		pr.ContentLength = rt
		resp = pr
	}
	total := resp.ContentLength
	etag := resp.Header.Get("ETag")
	effective := resp.Request.URL
	bind := ""
	if ordinaryHandlePublish {
		bind = a.requestBind(j, effective)
	}
	// Without a strong ETag the file's Last-Modified time identifies the version, as If-Range allows. This is used only
	// on the ordinary route (the guarded route keeps its stricter ETag identity).
	lastMod := resp.Header.Get("Last-Modified")
	strongETag := etag != "" && !strings.HasPrefix(etag, "W/")
	useModified := !strongETag && !ordinaryHandlePublish && lastMod != ""
	if useModified {
		if t, te := http.ParseTime(lastMod); te != nil || time.Since(t) < 0 {
			useModified = false
		}
		etag = ""
	}
	if resp.StatusCode != 200 || total < 1024*1024 || !strings.EqualFold(resp.Header.Get("Accept-Ranges"), "bytes") || (!strongETag && !useModified) {
		sailLogC("DOWNLOAD", "download: one connection only (status %d, size %d, ranges %q, strong ETag %t, Last-Modified %t)", resp.StatusCode, total, resp.Header.Get("Accept-Ranges"), strongETag, lastMod != "")
		return false, nil
	}
	a.mu.Lock()
	final, part := a.paths(j)
	oldETag := j.ETag
	oldModified := j.Modified
	oldTotal := j.Total
	oldSegments := j.SegmentCount
	overwriteDest := j.OverwriteDestination
	a.mu.Unlock()
	if st, e := os.Stat(part); e == nil && st.Size() > 0 {
		return false, nil
	}
	if _, e := os.Stat(final); e == nil && !overwriteDest {
		return true, errors.New("destination already exists")
	}
	if e = os.MkdirAll(filepath.Dir(part), 0700); e != nil {
		return true, e
	}
	if e = os.MkdirAll(a.jobFolder(j), 0700); e != nil {
		return true, e
	}
	a.mu.Lock()
	count := a.connectionLimitForURL(j.URL)
	a.mu.Unlock()
	if count < 1 {
		count = 4
	}
	if count == 1 {
		return false, nil
	}
	if count > 32 {
		count = 32
	}
	gated := ordinaryHandlePublish
	paths := make([]string, count)
	var segs []*os.File                // gated route: each segment is created exclusively by this attempt and only its own handle is used
	segSum := make([]hash.Hash, count) // running SHA-256 of what each segment holds: pause never re-reads gigabytes
	segLen := make([]int64, count)
	emptySegments := false // set once the bytes are safe elsewhere (joined) or the attempt is abandoned
	if gated {
		segs = make([]*os.File, count)
		defer func() { // own handles only, never by path. Kept segments get a checkpoint so a later attempt can verify them.
			a.finishSegments(j, segs, paths, segSum, segLen, emptySegments, etag, total, count, j.URL, bind)
		}()
	}
	if e := checkDownloadSpace(filepath.Dir(part), total); e != nil {
		return true, e
	}
	var done int64
	starts := make([]int64, count)
	ends := make([]int64, count)
	offsets := make([]int64, count)
	for i := 0; i < count; i++ {
		starts[i] = int64(i) * total / int64(count)
		ends[i] = int64(i+1)*total/int64(count) - 1
		paths[i] = part + ".segment-" + strconv.Itoa(i)
		if gated {
			paths[i] = part + "." + randomHex(8) + ".segment-" + strconv.Itoa(i)
		}
		if gated {
			{
				if h, name, hs, n := a.adoptSegment(ctx, j, i, ends[i]-starts[i]+1, etag, total, count, j.URL, bind); h != nil {
					segs[i], paths[i], offsets[i], segSum[i], segLen[i] = h, name, n, hs, n
					done += n
				}
				if ctx.Err() != nil {
					return true, ctx.Err()
				}
			}
			continue
		}
		if oldETag != etag || (useModified && oldModified != lastMod) || oldTotal != total || oldSegments != count {
			os.Remove(paths[i])
		}
		if st, e := os.Stat(paths[i]); e == nil {
			offsets[i] = st.Size()
		}
		if offsets[i] > ends[i]-starts[i]+1 {
			os.Remove(paths[i])
			offsets[i] = 0
		}
		done += offsets[i]
	}
	a.mu.Lock()
	if gated {
		a.reconcileSegmentState(j, segs, paths)
	}
	j.Done = done
	j.Total = total
	j.ETag = etag
	if useModified {
		j.Modified = lastMod
	}
	captureJobServerDate(j, resp.Header.Get("Last-Modified"))
	j.Connections = count
	j.SegmentCount = count
	j.Segments = make([]ConnectionInfo, count)
	for i := 0; i < count; i++ {
		j.Segments[i] = ConnectionInfo{Index: i + 1, Start: starts[i], End: ends[i], Done: offsets[i], Total: ends[i] - starts[i] + 1, Status: "waiting"}
	}
	a.save()
	a.mu.Unlock()
	defer func() { a.mu.Lock(); j.Connections = 0; a.mu.Unlock() }()
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errs := make(chan error, count)
	last := time.Now()
	lastBytes := done
	for i := 0; i < count; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.connectionState(j, i, "connecting")
			segmentLast := time.Now()
			segCheck := time.Now()
			segmentBytes := int64(0)
			defer func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				if j.Segments[i].Status != "complete" {
					j.Segments[i].Status = "stopped"
				}
				j.Segments[i].Speed = 0
			}()
			var got int64 // bytes this segment has already written, across attempts
			e := runSegment(child.Done(), hostOf(j.URL), count, func() error {
				start := starts[i] + offsets[i] + got
				end := ends[i]
				if start > end {
					a.connectionState(j, i, "complete")
					return nil
				}
				r, e := http.NewRequestWithContext(child, "GET", j.URL, nil)
				if e != nil {
					return e
				}
				setDownloadReferrer(r, referrer)
				r.Header.Set("Accept-Encoding", "identity")
				setDownloadUserAgent(r, userAgent)
				r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
				// If-Range, not If-Match: a per-node ETag that differs from the probe's
				// then answers 200 (detected below as unsupported) instead of failing
				// the whole attempt with 412.
				if useModified {
					r.Header.Set("If-Range", lastMod)
				} else {
					r.Header.Set("If-Range", etag)
				}
				res, e := client.Do(r)
				if e != nil {
					return transferErrorFor(j, e)
				}
				defer res.Body.Close()
				segBody := newStallBody(res.Body)
				if gated && (res.Request == nil || a.requestBind(j, res.Request.URL) != bind) {
					// Each request landed on a different effective address (for example a new signed redirect per
					// request): identity cannot be established across ranges, so no bytes are joined. The caller falls
					// back to one stream; nothing is dropped.
					return errRangeUnsupported
				}
				if res.StatusCode != 206 {
					if res.StatusCode == 429 || res.StatusCode == 503 {
						if count > 1 {
							learnHostLimit(res.Request.URL.Hostname(), count/2, time.Now())
							sailLogC("DOWNLOAD", "download: the server refused %d connections (HTTP %d); fewer are used for this host for a while", count, res.StatusCode)
						}
						// Rate-limited is not "ranges unsupported": falling back to one
						// stream would immediately ask the same server again and ignore
						// Retry-After. Propagate a transient error so the retry policy
						// waits as the server asked; kept segments resume then.
						return transientHTTPError{Code: res.StatusCode, RetryAfter: res.Header.Get("Retry-After")}
					}
					return errRangeUnsupported
				}
				if nonIdentityContentEncoding(res) {
					// Compressed segment bytes are not file bytes. One stream decides
					// and refuses a compressed body with a clear error.
					return errRangeUnsupported
				}
				var rs, re, rt int64
				if _, e = fmt.Sscanf(res.Header.Get("Content-Range"), "bytes %d-%d/%d", &rs, &re, &rt); e != nil || rs != start || re != end || rt != total || (!useModified && res.Header.Get("ETag") != etag) || (useModified && res.Header.Get("Last-Modified") != lastMod) {
					return errRangeUnsupported
				}
				if res.ContentLength >= 0 && res.ContentLength != end-start+1 {
					return errRangeUnsupported
				}
				var f *os.File
				if gated && segs[i] != nil {
					f = segs[i] // adopted after its checkpoint matched; appends continue through this handle
				} else if gated {
					f, e = openExclusiveStage(filepath.Dir(paths[i]), filepath.Base(paths[i]))
					if e != nil {
						return e
					}
					segSum[i] = sha256.New()
					segs[i] = f // closed and emptied by the deferred cleanup after every worker has stopped
				} else {
					f, e = os.OpenFile(paths[i], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
					if e != nil {
						return e
					}
					defer f.Close()
				}
				a.mu.Lock()
				j.ResumeEvidence = "validated"
				a.mu.Unlock()
				a.connectionState(j, i, "downloading")
				remaining := end - start + 1
				buf := make([]byte, 32768)
				for remaining > 0 {
					started := time.Now()
					want := int64(len(buf))
					if remaining < want {
						want = remaining
					}
					n, re := segBody.Read(buf[:want])
					if n > 0 {
						wn, we := f.Write(buf[:n])
						if gated && wn > 0 {
							segSum[i].Write(buf[:wn])
							segLen[i] += int64(wn)
						}
						if we != nil {
							return we
						}
						if wn != n {
							return io.ErrShortWrite
						}
						remaining -= int64(n)
						got += int64(n)
						a.mu.Lock()
						j.Done += int64(n)
						a.connectionBytes(j, i, int64(n))
						segmentBytes += int64(n)
						if time.Since(segmentLast) > 500*time.Millisecond {
							j.Segments[i].Speed = int64(float64(segmentBytes) / time.Since(segmentLast).Seconds())
							segmentBytes = 0
							segmentLast = time.Now()
						}
						limit := a.jobSpeedLimit(j)
						if time.Since(last) > 500*time.Millisecond {
							j.Speed = int64(float64(j.Done-lastBytes) / time.Since(last).Seconds())
							last = time.Now()
							lastBytes = j.Done
						}
						a.mu.Unlock()
						if gated && time.Since(segCheck) > 2*time.Second && segSum[i] != nil && f.Sync() == nil {
							a.recordSegment(j, i, paths[i], segSum[i], segLen[i], etag, total, count, bind)
							segCheck = time.Now()
						}
						if limit > 0 {
							wait := time.Duration(float64(n*count)/float64(limit)*float64(time.Second)) - time.Since(started)
							if wait > 0 {
								select {
								case <-child.Done():
									return child.Err()
								case <-time.After(wait):
								}
							}
						}
					}
					if re != nil {
						if remaining == 0 && re == io.EOF {
							break
						}
						return re
					}
					select {
					case <-child.Done():
						return child.Err()
					default:
					}
				}
				var extra [1]byte
				// Through segBody, so a server that sends the exact range but then holds
				// the body open is cut off by the stall guard instead of hanging here.
				n, e := segBody.Read(extra[:])
				if n != 0 || e != io.EOF {
					return errRangeUnsupported
				}
				a.connectionState(j, i, "complete")
				return f.Sync()
			})
			if e != nil {
				errs <- e
				cancel()
			}
		}()
	}
	wg.Wait()
	close(errs)
	var first error
	unsupported := false
	rateLimited := false
	for e := range errs {
		if e == errRangeUnsupported {
			unsupported = true
		}
		var transient transientHTTPError
		if errors.As(e, &transient) {
			// A rate limit outranks every other segment outcome: no in-line fallback
			// to one stream against the same server (see the segment 429/503 above).
			rateLimited = true
			first = e
			continue
		}
		if first == nil || errors.Is(first, context.Canceled) {
			first = e
		}
	}
	if rateLimited {
		unsupported = false
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if unsupported {
		if !gated { // the gated route keeps verified segments: a transient refusal must not erase completed data
			for _, p := range paths {
				os.Remove(p)
			}
		}
		a.mu.Lock()
		j.Done = 0
		j.Total = -1
		a.mu.Unlock()
		return false, nil
	}
	if first != nil {
		return true, first
	}
	if e = a.beginFinalizing(ctx, j); e != nil {
		return true, e
	}
	handlePublish := ordinaryHandlePublish
	var f *os.File
	if handlePublish {
		// Join into a file this call creates exclusively (fresh random name); only its own handle is used from here on.
		f, e = openExclusiveStage(filepath.Dir(part), ".sail-"+j.ID+"-join-"+randomHex(8)+".part")
	} else {
		f, e = os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	}
	if e != nil {
		return true, e
	}
	abort := func() { // the join file is this call's own: empty it through its own handle (never by path), then close
		if handlePublish {
			f.Truncate(0)
		}
		f.Close()
	}
	for i, p := range paths {
		if joinHook != nil {
			joinHook(i)
		}
		if e = ctx.Err(); e != nil {
			abort()
			return true, e
		}
		if gated {
			// Join from the handle this attempt wrote through, never from the segment's name.
			h := segs[i]
			if h == nil {
				abort()
				return true, errors.New("segment length mismatch")
			}
			st, e := h.Stat()
			if e != nil || st.Size() != ends[i]-starts[i]+1 {
				abort()
				return true, errors.New("segment length mismatch")
			}
			_, e = io.Copy(f, &contextFileReader{ctx: ctx, r: io.NewSectionReader(h, 0, st.Size())})
			if e != nil {
				abort()
				return true, e
			}
			continue
		}
		st, e := os.Stat(p)
		if e != nil || st.Size() != ends[i]-starts[i]+1 {
			abort()
			return true, errors.New("segment length mismatch")
		}
		in, e := os.Open(p)
		if e != nil {
			abort()
			return true, e
		}
		_, e = io.Copy(f, in)
		in.Close()
		if e != nil {
			abort()
			return true, e
		}
	}
	if handlePublish {
		// The finished join stays in its own file if publishing fails. The segments are emptied through their own handles by
		// the deferred cleanup (the join already holds every byte); only their empty names remain, never removed by path.
		defer f.Close()
		if e = f.Sync(); e != nil {
			return true, e
		}
		pe := a.publishOrdinaryHandle(ctx, j, f, final)
		if pe == nil {
			emptySegments = true // published: the final file holds every byte
		} else {
			// Segments stay (checkpointed, resumable) and so does the join the error message names; both are listed.
			a.mu.Lock()
			j.Leftovers = appendUnique(j.Leftovers, f.Name())
			a.mu.Unlock()
		}
		return true, pe
	}
	e = f.Sync()
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return true, e
	}
	if e = a.publishFile(ctx, j, part, final); e != nil {
		return true, e
	}
	for _, p := range paths {
		os.Remove(p)
	}
	return true, nil
}

func safeTransferRedirect(r *http.Request, via []*http.Request) error {
	if len(via) > 10 {
		return errors.New("too many redirects")
	}
	if r.URL.Scheme != "http" && r.URL.Scheme != "https" {
		return errors.New("unsupported redirect")
	}
	if via[len(via)-1].URL.Scheme == "https" && r.URL.Scheme == "http" {
		return errors.New("refused insecure HTTPS downgrade")
	}
	return nil
}

// adoptSegment opens the segment recorded by the last checkpoint without following links and takes it over only if the
// checkpoint belongs to this exact representation (ETag, total, segment count) and the regular file's size and SHA-256
// equal it. It returns the live hash so later writes extend it. A cancelled read adopts nothing and changes nothing.
func (a *App) adoptSegment(ctx context.Context, j *Job, i int, max int64, etag string, total int64, count int, url, bind string) (*os.File, string, hash.Hash, int64) {
	a.mu.Lock()
	var cp *SegmentCheckpoint
	for k := range j.SegmentState {
		if j.SegmentState[k].Index == i {
			c := j.SegmentState[k]
			cp = &c
		}
	}
	a.mu.Unlock()
	if cp == nil || cp.ETag != etag || cp.Total != total || cp.Count != count || cp.URL != url || cp.Bind != bind || bind == "" || cp.Size <= 0 || cp.Size > max {
		return nil, "", nil, 0
	}
	h, e := openPartForPublish(cp.Name, os.O_RDWR)
	if e != nil {
		return nil, "", nil, 0
	}
	st, se := h.Stat()
	if se != nil || st.Size() < cp.Size {
		h.Close()
		return nil, "", nil, 0
	}
	if st.Size() == cp.Size {
		hs := sha256.New()
		n, he := io.Copy(hs, &contextFileReader{ctx: ctx, r: io.NewSectionReader(h, 0, cp.Size)})
		if he == nil && n == cp.Size && fmt.Sprintf("%x", hs.Sum(nil)) == cp.SHA256 {
			if _, e := h.Seek(0, io.SeekEnd); e == nil {
				return h, cp.Name, hs, cp.Size
			}
		}
		h.Close()
		return nil, "", nil, 0
	}
	// Longer than the checkpoint (a crash after it): the tail is unproven and stays untouched. The verified prefix is
	// copied, hashed on the way, into a fresh exclusive segment, which is used only if the hash equals the checkpoint.
	defer h.Close()
	newName := filepath.Dir(cp.Name) + string(filepath.Separator) + strings.TrimSuffix(filepath.Base(cp.Name), ".segment-"+strconv.Itoa(i))
	newName = newName + "-r" + randomHex(4) + ".segment-" + strconv.Itoa(i)
	ns, ne := openExclusiveStage(filepath.Dir(newName), filepath.Base(newName))
	if ne != nil {
		return nil, "", nil, 0
	}
	hs := sha256.New()
	n, ce := io.Copy(io.MultiWriter(ns, hs), &contextFileReader{ctx: ctx, r: io.NewSectionReader(h, 0, cp.Size)})
	if ce == nil && n == cp.Size && fmt.Sprintf("%x", hs.Sum(nil)) == cp.SHA256 && ns.Sync() == nil {
		a.mu.Lock()
		j.Leftovers = appendUnique(j.Leftovers, cp.Name) // the original, tail included, is kept and listed
		a.mu.Unlock()
		return ns, newName, hs, cp.Size
	}
	ns.Truncate(0)
	ns.Close()
	return nil, "", nil, 0
}

// reconcileSegmentState runs once the new attempt's representation is fixed (caller holds a.mu): every checkpoint that was
// not adopted is listed in Leftovers, left untouched on disk, and dropped from the state, so it can never be adopted into a
// different representation later.
func (a *App) reconcileSegmentState(j *Job, segs []*os.File, paths []string) {
	var keep []SegmentCheckpoint
	for _, c := range j.SegmentState {
		if c.Index >= 0 && c.Index < len(segs) && segs[c.Index] != nil && paths[c.Index] == c.Name {
			keep = append(keep, c)
			continue
		}
		j.Leftovers = appendUnique(j.Leftovers, c.Name)
	}
	j.SegmentState = keep
}

func appendUnique(l []string, v string) []string {
	for _, x := range l {
		if x == v {
			return l
		}
	}
	return append(l, v)
}

// finishSegments ends an attempt on the handle-bound route. Emptied: the bytes are elsewhere, so each segment is emptied
// through its own handle. Otherwise each non-empty segment is recorded with the running hash of what it holds, bound to
// this representation, so a later attempt can verify and continue it. Entries for segments this attempt never opened are
// kept as they were. No file is read here, so pausing never waits on a long hash.
func (a *App) finishSegments(j *Job, segs []*os.File, paths []string, sums []hash.Hash, lens []int64, empty bool, etag string, total int64, count int, url, bind string) {
	fresh := map[int]SegmentCheckpoint{}
	any := false
	for i, h := range segs {
		if h == nil {
			continue
		}
		any = true
		if empty {
			h.Truncate(0)
		} else if sums[i] != nil && lens[i] > 0 {
			if st, e := h.Stat(); e == nil && st.Size() == lens[i] {
				fresh[i] = SegmentCheckpoint{Index: i, Name: paths[i], Size: lens[i], SHA256: fmt.Sprintf("%x", sums[i].Sum(nil)), ETag: etag, Total: total, Count: count, URL: url, Bind: bind}
			}
		}
		h.Close()
	}
	if !any {
		return
	}
	a.mu.Lock()
	var cps []SegmentCheckpoint
	for _, c := range j.SegmentState {
		if _, ok := fresh[c.Index]; ok || (c.Index < len(segs) && segs[c.Index] != nil) {
			continue // replaced by this attempt's record (or dropped if its handle produced none)
		}
		if !empty {
			cps = append(cps, c)
		}
	}
	for i := 0; i < len(segs); i++ {
		if c, ok := fresh[i]; ok {
			cps = append(cps, c)
		}
	}
	j.SegmentState = cps
	if empty {
		var keep []string
		for _, l := range j.Leftovers {
			drop := false
			for _, p := range paths {
				drop = drop || l == p
			}
			if !drop {
				keep = append(keep, l)
			}
		}
		j.Leftovers = keep
	} else {
		for _, c := range fresh {
			j.Leftovers = appendUnique(j.Leftovers, c.Name)
		}
	}
	a.saveCheckpoint(j)
	a.mu.Unlock()
}

// joinHook is a test seam that runs before each segment is joined.
var joinHook func(i int)

// recordSegment stores a periodic checkpoint for one segment (the caller has synced it), so a crash before the stop record
// still leaves something a later attempt can verify. It runs outside the global lock except for the state update.
func (a *App) recordSegment(j *Job, i int, name string, sum hash.Hash, n int64, etag string, total int64, count int, bind string) {
	if n <= 0 {
		return
	}
	cp := SegmentCheckpoint{Index: i, Name: name, Size: n, SHA256: fmt.Sprintf("%x", sum.Sum(nil)), ETag: etag, Total: total, Count: count, URL: j.URL, Bind: bind}
	a.mu.Lock()
	replaced := false
	for k := range j.SegmentState {
		if j.SegmentState[k].Index == i {
			j.SegmentState[k] = cp
			replaced = true
		}
	}
	if !replaced {
		j.SegmentState = append(j.SegmentState, cp)
	}
	j.Leftovers = appendUnique(j.Leftovers, name)
	a.saveCheckpoint(j)
	a.mu.Unlock()
}
