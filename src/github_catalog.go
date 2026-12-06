package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// GitHub's release API answers a plain GET with a small hourly allowance shared by everyone on the same address,
// so a busy day answers 403 or 429 with nothing useful in it. A failed catalogue must not turn into a failed
// check in front of the user: the last good answer is kept and used instead.

// catalogCacheDir is the app data folder, set once at start, where the last good catalogue is written.
var catalogCacheDir string

type catalogCacheEntry struct {
	at  time.Time
	raw []byte
}

var catalogCache = struct {
	sync.Mutex
	m map[string]catalogCacheEntry
}{m: map[string]catalogCacheEntry{}}

// catalogCacheMaxAge is how long a saved answer may be used when GitHub refuses. A release list older than this
// is not offered as current.
const catalogCacheMaxAge = 14 * 24 * time.Hour

func catalogCachePath(name string) string {
	if catalogCacheDir == "" {
		return ""
	}
	return filepath.Join(catalogCacheDir, "release-cache", name+".json")
}

func catalogCacheLoad(name string) ([]byte, bool) {
	catalogCache.Lock()
	if e, ok := catalogCache.m[name]; ok && time.Since(e.at) < catalogCacheMaxAge {
		catalogCache.Unlock()
		return e.raw, true
	}
	catalogCache.Unlock()
	p := catalogCachePath(name)
	if p == "" {
		return nil, false
	}
	fi, err := os.Stat(p)
	if err != nil || time.Since(fi.ModTime()) > catalogCacheMaxAge {
		return nil, false
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) == 0 {
		return nil, false
	}
	catalogCache.Lock()
	catalogCache.m[name] = catalogCacheEntry{at: fi.ModTime(), raw: b}
	catalogCache.Unlock()
	return b, true
}

func catalogCacheStore(name string, raw []byte) {
	catalogCache.Lock()
	catalogCache.m[name] = catalogCacheEntry{at: time.Now(), raw: raw}
	catalogCache.Unlock()
	p := catalogCachePath(name)
	if p == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, p)
	}
}

// fetchGitHubCatalog reads one GitHub releases catalogue. A rate limit or a server error is retried twice with a
// growing wait, and when GitHub still refuses the last good answer is used, so the caller can carry on with what
// it knew a moment ago instead of showing a failure.
func fetchGitHubCatalog(ctx context.Context, name, url, userAgent string) ([]byte, error) {
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" || len(via) > 3 {
			return errors.New("Untrusted catalog redirect")
		}
		return nil
	}}
	var lastErr error
	for attempt, wait := 0, 700*time.Millisecond; attempt < 3; attempt, wait = attempt+1, wait*3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
		req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
		if e != nil {
			return nil, e
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, e := client.Do(req)
		if e != nil {
			lastErr = e
			continue
		}
		body, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if e != nil {
			lastErr = e
			continue
		}
		switch {
		case resp.StatusCode == 200:
			catalogCacheStore(name, body)
			return body, nil
		case resp.StatusCode == 403, resp.StatusCode == 429, resp.StatusCode >= 500:
			lastErr = errors.New("GitHub is limiting requests right now")
			sailLogC("CATALOG", "%s: GitHub answered %d, attempt %d of 3", name, resp.StatusCode, attempt+1)
		default:
			lastErr = errors.New("The catalogue is not available right now")
			break
		}
	}
	if raw, ok := catalogCacheLoad(name); ok {
		sailLogC("CATALOG", "%s: using the last good answer after %v", name, lastErr)
		return raw, nil
	}
	return nil, lastErr
}
