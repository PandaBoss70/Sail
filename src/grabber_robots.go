package main

import (
	"bufio"
	"errors"
	"strings"
	"unicode/utf8"
)

// Conservative initial robots subset, not a full RFC9309 implementation.
// Unsupported directives/patterns fail closed rather than being ignored.
// Only universal-agent policy is accepted. Named groups require review.
type sailGrabberRobots struct {
	allow, deny []string
	valid       bool
	origin      string
}

func parseGrabberRobots(raw []byte) (sailGrabberRobots, error) {
	var out sailGrabberRobots
	bad := errors.New("Grabber robots policy requires review")
	if len(raw) > 524288 || !utf8.Valid(raw) {
		return out, bad
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(string(raw), "\ufeff")))
	scanner.Buffer(make([]byte, 4096), 8192)
	group := false
	for scanner.Scan() {
		line := scanner.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return out, bad
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		switch key {
		case "user-agent":
			if value != "*" {
				return out, bad
			}
			group = true
		case "allow", "disallow":
			if !group {
				return out, bad
			}
			if value == "" {
				continue
			}
			if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "*?$%\\") {
				return out, bad
			}
			for _, r := range value {
				if r < 32 || r > 126 {
					return out, bad
				}
			}
			if key == "allow" {
				out.allow = append(out.allow, value)
			} else {
				out.deny = append(out.deny, value)
			}
		default:
			return out, bad
		}
	}
	if scanner.Err() != nil {
		return out, bad
	}
	out.valid = true
	return out, nil
}
func (r sailGrabberRobots) allows(raw string) bool {
	if !r.valid {
		return false
	}
	u, e := canonicalGrabberURL(raw)
	if e != nil || (r.origin == "" || u.Scheme+"://"+u.Host != r.origin) {
		return false
	}
	p := u.EscapedPath()
	if strings.Contains(p, "%") {
		return false
	}
	longest := -1
	allow := true
	for _, v := range r.deny {
		if strings.HasPrefix(p, v) && len(v) > longest {
			longest = len(v)
			allow = false
		}
	}
	for _, v := range r.allow {
		if strings.HasPrefix(p, v) && len(v) >= longest {
			longest = len(v)
			allow = true
		}
	}
	return allow
}
