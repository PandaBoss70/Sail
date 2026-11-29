package main

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"sync"
	"time"
)

// Page/robots metadata budget, distinct from the user's direct-file body
// quota. Counts bytes actually returned by the Reader, including refusal byte.
// One active operation per budget. Request attempts and bytes are not refunded.
type sailGrabberBudget struct {
	mu       sync.Mutex
	Requests int
	Bytes    int64
	busy     bool
}

func newGrabberBudget(requests int, bytes int64) (*sailGrabberBudget, error) {
	if requests < 1 || requests > 51 || bytes < 1 || bytes > 32<<20 {
		return nil, errors.New("Grabber metadata budget is invalid")
	}
	return &sailGrabberBudget{Requests: requests, Bytes: bytes}, nil
}
func (b *sailGrabberBudget) begin() (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.busy || b.Requests < 1 || b.Bytes < 1 {
		return 0, errors.New("Grabber metadata budget exhausted")
	}
	b.Requests--
	b.busy = true
	return b.Bytes, nil
}
func (b *sailGrabberBudget) finish(n int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Bytes -= n
	if b.Bytes < 0 {
		b.Bytes = 0
	}
	b.busy = false
}

// Isolated low-level fetch. Caller must approve robots and exact scope before
// a page fetch. Client is private/test-injected; production must use guarded
// client, never a browser session or the ordinary download-client fallback.
func fetchGrabberMetadata(ctx context.Context, guard *sailGuardedGrabberClient, raw, ua, kind string, b *sailGrabberBudget) ([]byte, error) {
	bad := errors.New("Grabber page could not be read safely")
	if guard == nil || guard.client == nil || b == nil || (kind != "html" && kind != "robots") {
		return nil, bad
	}
	u, e := canonicalGrabberURL(raw)
	if e != nil {
		return nil, bad
	}
	allowance, e := b.begin()
	if e != nil {
		return nil, e
	}
	var consumed int64
	defer func() { b.finish(consumed) }()
	cap := int64(1 << 20)
	if kind == "robots" {
		cap = 524288
	}
	if allowance < cap {
		cap = allowance
	}
	if cap < 1 {
		return nil, bad
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil, bad
	}
	setDownloadUserAgent(r, ua)
	r.Header.Set("Accept-Encoding", "identity")
	if kind == "html" {
		r.Header.Set("Accept", "text/html")
	} else {
		r.Header.Set("Accept", "text/plain")
	}
	private := *guard.client
	private.Jar = nil
	private.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, e := private.Do(r)
	if e != nil {
		return nil, bad
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Uncompressed || (response.Header.Get("Content-Encoding") != "" && response.Header.Get("Content-Encoding") != "identity") || len(response.Header.Values("Content-Type")) > 1 {
		return nil, bad
	}
	mt, parameters, e := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if e != nil {
		return nil, bad
	}
	if charset := parameters["charset"]; !supportedGrabberCharset(charset) {
		return nil, bad
	}
	if kind == "html" && mt != "text/html" {
		return nil, bad
	}
	if kind == "robots" && mt != "text/plain" {
		return nil, bad
	}
	if response.ContentLength > cap {
		return nil, errors.New("Grabber metadata response is too large")
	}
	// Known HTTP length permits exact budget use. Unknown/chunked bodies
	// reserve one byte for overflow detection, without exceeding the budget.
	limit := cap + 1
	if response.ContentLength >= 0 {
		limit = response.ContentLength
	} else if limit > allowance {
		cap--
		limit = cap + 1
	}
	if cap < 0 {
		return nil, errors.New("Grabber metadata budget exhausted")
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, limit))
	consumed = int64(len(body))
	if e != nil {
		return nil, bad
	}
	if response.ContentLength >= 0 && consumed != response.ContentLength {
		return nil, bad
	}
	if consumed > cap {
		return nil, errors.New("Grabber metadata response is too large")
	}
	return body, nil
}
