package main

import (
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Clipboard link capture core. It is platform independent and has no listener:
// no source feeds it yet, so the feature is unavailable (clipboardAvailable).
// Clipboard text is never logged, persisted or put in general state. Candidates
// live in memory only, expire, and are matched to the exact address.

const (
	clipMaxText    = 64 << 10
	clipMaxLinks   = 10
	clipMaxURL     = 2048
	clipTTL        = 5 * time.Minute
	clipMaxPending = 20
)

// Only what the downloader can actually fetch (validateURL: http and https).
func extractClipboardLinks(text string) []string {
	if len(text) > clipMaxText {
		text = text[:clipMaxText]
	}
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '"' || r == '\'' || r == '<' || r == '>'
	}) {
		f = strings.TrimLeft(f, "([{")
		f = trimLinkEnd(f)
		lf := strings.ToLower(f)
		if !strings.HasPrefix(lf, "http://") && !strings.HasPrefix(lf, "https://") {
			continue
		}
		if len(f) > clipMaxURL {
			continue
		}
		_, e := url.Parse(f)
		if e != nil || validateURL(f) != nil {
			continue
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
		if len(out) == clipMaxLinks {
			break
		}
	}
	return out
}

type clipCandidate struct {
	ID      string
	URL     string
	Expires time.Time
}

type clipStore struct {
	mu    sync.Mutex
	items []clipCandidate
	seq   int
	now   func() time.Time
}

func (s *clipStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *clipStore) prune() {
	t := s.clock()
	kept := s.items[:0]
	for _, c := range s.items {
		if c.Expires.After(t) {
			kept = append(kept, c)
		}
	}
	s.items = kept
}

// offer adds links that are not already queued as jobs (known) or pending.
func (s *clipStore) offer(links []string, known func(string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	for _, l := range links {
		dup := known != nil && known(l)
		for _, c := range s.items {
			if c.URL == l {
				dup = true
			}
		}
		if dup {
			continue
		}
		s.seq++
		// Newest wins: bounded total, oldest dropped first.
		for len(s.items) >= clipMaxPending {
			s.items = s.items[1:]
		}
		s.items = append(s.items, clipCandidate{ID: fmt.Sprintf("clip%d-%d", s.clock().UnixNano(), s.seq), URL: l, Expires: s.clock().Add(clipTTL)})
	}
}

func (s *clipStore) list() []clipCandidate {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	return append([]clipCandidate(nil), s.items...)
}

// take removes and returns the URL only if the id and the shown address match
// a live candidate. A stale or changed prompt gets nothing.
func (s *clipStore) take(id, shown string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	for i, c := range s.items {
		if c.ID == id && c.URL == shown {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return c.URL, true
		}
	}
	return "", false
}

func (s *clipStore) clear() { s.mu.Lock(); s.items = nil; s.mu.Unlock() }

// Trims sentence punctuation, and a closing bracket only when it has no opener
// inside the link (so Foo_(bar) stays whole).
func trimLinkEnd(f string) string {
	for len(f) > 0 {
		last := f[len(f)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?':
			f = f[:len(f)-1]
			continue
		case ')', ']', '}':
			open := map[byte]byte{')': '(', ']': '[', '}': '{'}[last]
			if strings.Count(f, string(open)) < strings.Count(f, string(last)) {
				f = f[:len(f)-1]
				continue
			}
		}
		return f
	}
	return f
}
