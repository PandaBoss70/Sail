package main

import (
	"errors"
	"net/url"
	"path"
	"strings"
)

// Pure filename-only wildcard filters. They never choose destinations or infer
// page exploration. Unknown file size is not guessed into a bounded interval.
type sailGrabberFilter struct {
	Include, Exclude []string
	Min, Max         int64
}

func newGrabberFilter(include, exclude string, min, max int64) (sailGrabberFilter, error) {
	var out sailGrabberFilter
	if min < 0 || max < 0 || (max > 0 && min > max) || max > 1<<50 {
		return out, errors.New("Grabber file size limits are invalid")
	}
	parse := func(raw string) ([]string, error) {
		if len(raw) > 2048 {
			return nil, errors.New("Grabber filter is too long")
		}
		if strings.TrimSpace(raw) == "" {
			return nil, nil
		}
		parts := strings.Split(raw, ",")
		if len(parts) > 32 {
			return nil, errors.New("Grabber has too many file filters")
		}
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.ToLower(strings.TrimSpace(p))
			if p == "" || len(p) > 128 || strings.ContainsAny(p, "/\\[]?\x00\r\n") {
				return nil, errors.New("Grabber accepts filename filters with an asterisk only")
			}
			out = append(out, p)
		}
		return out, nil
	}
	var e error
	out.Include, e = parse(include)
	if e != nil {
		return out, e
	}
	out.Exclude, e = parse(exclude)
	if e != nil {
		return out, e
	}
	out.Min = min
	out.Max = max
	return out, nil
}
func grabberWildcard(pattern, value string) bool {
	// Linear-space glob with '*' only, bounded patterns/filenames at admission.
	p, v, star, retry := 0, 0, -1, 0
	for v < len(value) {
		if p < len(pattern) && pattern[p] == value[v] {
			p++
			v++
			continue
		}
		if p < len(pattern) && pattern[p] == '*' {
			star = p
			p++
			retry = v
			continue
		}
		if star >= 0 {
			p = star + 1
			retry++
			v = retry
			continue
		}
		return false
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}
func (f sailGrabberFilter) accept(raw string, size int64, known bool) bool {
	u, e := canonicalGrabberURL(raw)
	if e != nil || strings.HasSuffix(u.Path, "/") {
		return false
	}
	name, e := url.PathUnescape(path.Base(u.EscapedPath()))
	if e != nil || len(name) > 1024 || name == "/" || name == "." || strings.Contains(name, ";") || strings.TrimSpace(name) != name || strings.TrimRight(name, ". ") != name {
		return false
	}
	name = strings.ToLower(name)
	match := len(f.Include) == 0
	for _, p := range f.Include {
		if grabberWildcard(p, name) {
			match = true
			break
		}
	}
	if !match {
		return false
	}
	for _, p := range f.Exclude {
		if grabberWildcard(p, name) {
			return false
		}
	}
	if !known {
		return f.Min == 0 && f.Max == 0
	}
	return size >= 0 && size <= 1<<50 && size >= f.Min && (f.Max == 0 || size <= f.Max)
}
