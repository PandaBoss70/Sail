package main

import (
	"bytes"
	"errors"
	"golang.org/x/net/html"
	"io"
	"mime"
	"strings"
	"unicode/utf8"
)

var errGrabberCandidateCap = errors.New("Grabber candidate limit reached")
var errGrabberParserCap = errors.New("Grabber parser workload limit reached")

func supportedGrabberCharset(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "" || v == "utf-8" || v == "utf8" || v == "us-ascii"
}

type sailGrabberLink struct{ URL, Kind string }

// HTML tokenizer only, no scripts, DOM loading, forms or subrequests. Candidates
// Duplicate attributes follow the maintained tokenizer first-value semantics.
// Candidate discovery and exploration stay separate; these links are not downloads or authority.
func extractGrabberLinks(scope sailGrabberScope, page string, body []byte) ([]sailGrabberLink, error) {
	bad := errors.New("Grabber HTML needs review")
	if len(body) > 1<<20 || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return nil, bad
	}
	if v, e := scope.resolve(scope.Start, page); e != nil || v != page {
		return nil, bad
	}
	z := html.NewTokenizer(bytes.NewReader(body))
	z.SetMaxBuf(65536)
	base := page
	rawLinks := make([]sailGrabberLink, 0)
	tokens := 0
	baseSeen := false
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() == io.EOF {
				out := make([]sailGrabberLink, 0)
				seen := map[string]bool{}
				eligible := 0
				for _, link := range rawLinks {
					resolved, e := scope.resolve(base, link.URL)
					if e != nil {
						continue
					}
					eligible++
					if eligible > 2000 {
						return out, errGrabberParserCap
					}
					if seen[resolved] {
						continue
					}
					if len(out) >= scope.Candidates {
						return out, errGrabberCandidateCap
					}
					seen[resolved] = true
					out = append(out, sailGrabberLink{URL: resolved, Kind: link.Kind})
				}
				return out, nil
			}
			return nil, bad
		}
		tokens++
		if tokens > 50000 {
			return nil, bad
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag, more := z.TagName()
		name := string(tag)
		attrs := map[string]string{}
		for more {
			key, val, next := z.TagAttr()
			more = next
			k := string(key)
			if _, ok := attrs[k]; ok {
				return nil, bad
			}
			attrs[k] = string(val)
		}
		if name == "meta" {
			if charset := strings.ToLower(strings.TrimSpace(attrs["charset"])); !supportedGrabberCharset(charset) {
				return nil, bad
			}
			if strings.EqualFold(strings.TrimSpace(attrs["http-equiv"]), "content-type") {
				_, parameters, e := mime.ParseMediaType(attrs["content"])
				if e != nil {
					return nil, bad
				}
				if c := strings.ToLower(parameters["charset"]); !supportedGrabberCharset(c) {
					return nil, bad
				}
			}
		}
		if name == "base" {
			if baseSeen {
				return nil, bad
			}
			baseSeen = true
			if raw, ok := attrs["href"]; ok {
				resolved, e := scope.resolve(page, raw)
				if e != nil {
					return nil, bad
				}
				base = resolved
			}
			continue
		}
		attr, linkKind := "", "asset"
		switch name {
		case "a":
			attr = "href"
			linkKind = "unclassified-link"
		case "img", "audio", "video", "source":
			attr = "src"
		default:
			continue
		}
		raw, ok := attrs[attr]
		if !ok || strings.TrimSpace(raw) == "" || strings.ContainsRune(raw, '\ufffd') {
			continue
		}
		// Scope filtering and workload counting happen after the final base is known.
		// Storage is still bounded by the HTML body and token limits.
		rawLinks = append(rawLinks, sailGrabberLink{URL: raw, Kind: linkKind})
	}
}
