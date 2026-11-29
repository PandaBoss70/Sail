package main

import (
	"context"
	"errors"
	"path"
	"strings"
)

type sailGrabberResult struct {
	Links   []sailGrabberLink
	Pages   int
	Stopped bool
	Status  string
	// Authenticated is true when pages were requested with a saved login. OmittedCredentialLinks counts findings
	// dropped because their address contained a known form of the saved login.
	Authenticated          bool
	OmittedCredentialLinks int
}

// Initial explicit traversal, no App/UI/queue admission. Candidate URLs remain
// private in memory and may contain path secrets. Caller must not log them.
// Page depth derives only from the BFS parent, never supplied for a child.
func (s *sailGrabberSession) discover(ctx context.Context) (sailGrabberResult, error) {
	out := sailGrabberResult{Status: "not-started", Authenticated: s.redact != nil}
	if e := s.loadRobots(ctx); e != nil {
		out.Status = "robots-review"
		return out, e
	}
	type page struct {
		url   string
		depth int
	}
	pending := []page{{s.scope.Start, 0}}
	visited := map[string]bool{}
	scheduled := map[string]bool{s.scope.Start: true}
	seen := map[string]bool{}
	for len(pending) > 0 {
		if e := ctx.Err(); e != nil {
			out.Status = "canceled-partial"
			out.Stopped = true
			return out, e
		}
		next := pending[0]
		pending = pending[1:]
		if visited[next.url] {
			continue
		}
		if out.Pages >= s.scope.Pages {
			out.Stopped = true
			out.Status = "page-limit-partial"
			break
		}
		visited[next.url] = true
		data, e := s.page(ctx, next.url, next.depth)
		out.Pages++
		if e != nil {
			out.Stopped = true
			out.Status = "page-failed-partial"
			if ctx.Err() != nil {
				out.Status = "canceled-partial"
				return out, ctx.Err()
			}
			return out, errors.New("Grabber page attempt failed; partial findings need review")
		}
		links, e := extractGrabberLinks(s.scope, next.url, data)
		extractionErr := e
		if e != nil && !errors.Is(e, errGrabberCandidateCap) {
			out.Stopped = true
			out.Status = "html-review-partial"
			if errors.Is(e, errGrabberParserCap) {
				out.Status = "parser-limit-partial"
			}
			return out, e
		}
		for _, link := range links {
			// A page can echo the request header or credential. Never list, schedule, stage or save such an address.
			if s.redact != nil && s.redact(link.URL) != link.URL {
				out.OmittedCredentialLinks++
				continue
			}
			if !seen[link.URL] {
				if len(out.Links) >= s.scope.Candidates {
					out.Stopped = true
					out.Status = "candidate-limit-partial"
					return out, errors.New("Grabber candidate limit reached")
				}
				seen[link.URL] = true
				out.Links = append(out.Links, link)
			}
			// Conservative HTML path hint only. Never HEAD-probe every asset. Wrong
			// MIME stops safely instead of reading/downloading arbitrary linked files.
			if link.Kind == "unclassified-link" && next.depth < s.scope.Depth {
				u, e := canonicalGrabberURL(link.URL)
				if e != nil {
					continue
				}
				ext := strings.ToLower(path.Ext(u.Path))
				if ext == ".html" || ext == ".htm" || strings.HasSuffix(u.Path, "/") {
					if !scheduled[link.URL] {
						scheduled[link.URL] = true
						pending = append(pending, page{link.URL, next.depth + 1})
					}
				}
			}
		}
		if extractionErr != nil {
			out.Stopped = true
			out.Status = "candidate-limit-partial"
			return out, extractionErr
		}
	}
	if !out.Stopped {
		out.Status = "finished-limited-scan"
	}
	return out, nil
}
