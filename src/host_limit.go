package main

import (
	"strings"
	"sync"
	"time"
)

// A server that refuses extra connections (HTTP 429 or 503 on a range request) teaches Sail a lower limit for that
// host. It lasts ten minutes, is kept in memory only, and never raises a limit the user set.
const learnedHostLimitTTL = 10 * time.Minute

var learnedHosts = struct {
	sync.Mutex
	m map[string]learnedHost
}{m: map[string]learnedHost{}}

type learnedHost struct {
	limit   int
	expires time.Time
}

func learnHostLimit(host string, limit int, now time.Time) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return
	}
	if limit < 1 {
		limit = 1
	}
	learnedHosts.Lock()
	defer learnedHosts.Unlock()
	if old, ok := learnedHosts.m[host]; ok && now.Before(old.expires) && old.limit <= limit {
		limit = old.limit
	}
	learnedHosts.m[host] = learnedHost{limit: limit, expires: now.Add(learnedHostLimitTTL)}
}

func learnedHostLimit(host string, now time.Time) int {
	learnedHosts.Lock()
	defer learnedHosts.Unlock()
	l, ok := learnedHosts.m[host]
	if !ok {
		return 0
	}
	if !now.Before(l.expires) {
		delete(learnedHosts.m, host)
		return 0
	}
	return l.limit
}
