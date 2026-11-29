package main

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
)

// ConnectionRule is scoped to an exact DNS name/IP, or subdomains of *.name.
// Wildcards never include the apex. Most-specific matching rule wins.
type ConnectionRule struct {
	Host        string
	Connections int
}

func normalizeConnectionRules(input []ConnectionRule) ([]ConnectionRule, error) {
	if len(input) > 200 {
		return nil, errors.New("Maximum 200 server connection rules")
	}
	out := make([]ConnectionRule, 0, len(input))
	seen := map[string]bool{}
	for _, r := range input {
		h := strings.ToLower(strings.TrimSpace(r.Host))
		wild := strings.HasPrefix(h, "*.")
		base := h
		if wild {
			base = strings.TrimPrefix(h, "*.")
		}
		base = strings.TrimSuffix(base, ".")
		if r.Connections < 1 || r.Connections > 32 || base == "" || strings.ContainsAny(base, "/\\:@?# \t\r\n*") {
			// IPv6 literal is accepted without brackets or a port.
			if wild || net.ParseIP(base) == nil || r.Connections < 1 || r.Connections > 32 {
				return nil, errors.New("Enter a server name or IP and connections from 1 to 32")
			}
		}
		if ip := net.ParseIP(base); ip != nil {
			if wild {
				return nil, errors.New("IP addresses cannot use wildcards")
			}
			base = ip.String()
		} else {
			if len(base) > 253 {
				return nil, errors.New("Server name is too long")
			}
			for _, label := range strings.Split(base, ".") {
				if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
					return nil, errors.New("Invalid server name")
				}
				for _, c := range label {
					if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
						return nil, errors.New("Use an ASCII server name, or its punycode form")
					}
				}
			}
		}
		h = base
		if wild {
			h = "*." + base
		}
		if seen[h] {
			return nil, errors.New("Duplicate server connection rule")
		}
		seen[h] = true
		out = append(out, ConnectionRule{Host: h, Connections: r.Connections})
	}
	return out, nil
}

// Caller holds a.mu. Rules choose the transfer's range count, not queue concurrency.
func (a *App) connectionLimitForURL(raw string) int {
	n := a.state.MaxConnections
	if n < 1 {
		n = 4
	}
	if n > 32 {
		n = 32
	}
	u, e := url.Parse(raw)
	if e != nil {
		return n
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	best := -1
	for _, r := range a.state.ConnectionRules {
		match := host == r.Host
		score := len(r.Host) * 2
		if strings.HasPrefix(r.Host, "*.") {
			base := r.Host[2:]
			match = strings.HasSuffix(host, "."+base)
			score = len(base)*2 - 1
		}
		if match && score > best && r.Connections >= 1 && r.Connections <= 32 {
			n = r.Connections
			best = score
		}
	}
	if learned := learnedHostLimit(host, time.Now()); best < 0 && learned > 0 && learned < n { // a rule the user wrote always wins
		n = learned
	}
	return n
}

// Caller holds a.mu. nil inherits global; zero explicitly means unlimited.
func (a *App) jobSpeedLimit(j *Job) int64 {
	if j.SpeedLimitOverride != nil {
		return *j.SpeedLimitOverride
	}
	global := a.sharedGlobalLimit(j)
	if q := a.queueByID(j.QueueID); q != nil && q.SpeedLimit > 0 {
		sharing := int64(0)
		for _, other := range a.state.Jobs {
			if other.Running && other.SpeedLimitOverride == nil && (other.QueueID == q.ID || (other.QueueID == "" && q.ID == "main")) {
				sharing++
			}
		}
		if sharing < 1 || !j.Running {
			sharing = 1
		}
		share := q.SpeedLimit / sharing
		if share < 1024 {
			share = 1024
		}
		if global == 0 || share < global {
			return share
		}
	}
	return global
}

// sharedGlobalLimit splits the application-wide speed limit between the downloads that are running without a limit
// of their own, so the limit holds for the whole application instead of applying to each download separately.
// Caller holds a.mu.
func (a *App) sharedGlobalLimit(j *Job) int64 {
	limit := a.state.Limit
	if limit <= 0 {
		return limit
	}
	sharing := int64(0)
	for _, other := range a.state.Jobs {
		if other.Running && other.SpeedLimitOverride == nil {
			sharing++
		}
	}
	if sharing < 1 || !j.Running {
		sharing = 1
	}
	share := limit / sharing
	if share < 1024 {
		share = 1024
	}
	return share
}
func (a *App) setJobSpeedLimit(id string, limit *int64) error {
	if limit != nil && (*limit < 0 || *limit > 1024*1024*1024) {
		return errors.New("Invalid per-download speed limit")
	}
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if j.Status == "complete" || j.Status == "canceled" {
			return errors.New("This download is no longer active")
		}
		if j.IsVideo && j.Running {
			return errors.New("Pause the video before changing its speed limit")
		}
		old := j.SpeedLimitOverride
		j.SpeedLimitOverride = nil
		if limit != nil {
			v := *limit
			j.SpeedLimitOverride = &v
		}
		if e := a.save(); e != nil {
			j.SpeedLimitOverride = old
			return e
		}
		return nil
	}
	return errors.New("Download not found")
}
func (a *App) setConnectionRules(rules []ConnectionRule) error {
	normalized, e := normalizeConnectionRules(rules)
	if e != nil {
		return e
	}
	old := a.state.ConnectionRules
	a.state.ConnectionRules = normalized
	if e = a.save(); e != nil {
		a.state.ConnectionRules = old
	}
	return e
}
