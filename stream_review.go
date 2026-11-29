package main

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Manifest review is read-only. It fetches one HLS (.m3u8) or DASH (.mpd) manifest over HTTPS with Sail's own guarded client
// (no cookies, no credentials, no proxy, redirects only to HTTPS, public addresses only), lists the variants it declares and
// whether the manifest declares protection. It starts no download and does not run the stream tool. Variant playlists are not
// fetched, so their own protection is not checked here.

type StreamVariant struct {
	URL        string `json:"url,omitempty"`
	ID         string `json:"id,omitempty"`
	Bandwidth  int    `json:"bandwidth,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	Codecs     string `json:"codecs,omitempty"`
	Kind       string `json:"kind,omitempty"` // video, audio, subtitles or mixed
	Language   string `json:"language,omitempty"`
}

type StreamReview struct {
	Format   string          `json:"format"` // hls-master, hls-media, dash
	Variants []StreamVariant `json:"variants"`
	Capped   bool            `json:"capped,omitempty"`
	// Variant playlists named by an HLS master: how many it names, how many were fetched and read, and how many of
	// those declare protection. Playlists beyond the cap, unreadable ones and non-HTTPS ones count as not checked.
	ChildTotal     int `json:"childTotal,omitempty"`
	ChildChecked   int `json:"childChecked,omitempty"`
	ChildProtected int `json:"childProtected,omitempty"`
}

const streamReviewMaxChildChecks = 8

// streamReviewChildBudget is the total time all variant playlist reads may take together.
const streamReviewChildBudget = 15 * time.Second

const streamReviewMaxVariants = 200

func parseStreamReview(body string, base *url.URL) (StreamReview, error) {
	if _, e := scanStreamManifest(body); e != nil {
		return StreamReview{}, e
	}
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	trim := strings.TrimSpace(body)
	if strings.HasPrefix(trim, "<") {
		return parseDashReview(body)
	}
	return parseHLSReview(trim, base)
}

func resolveRef(base *url.URL, ref string) string {
	u, e := url.Parse(strings.TrimSpace(ref))
	if e != nil || base == nil {
		return ""
	}
	r := base.ResolveReference(u)
	if r.Scheme != "https" || r.User != nil || r.Hostname() == "" {
		return ""
	}
	return r.String()
}

func parseHLSReview(body string, base *url.URL) (StreamReview, error) {
	out := StreamReview{Format: "hls-media"}
	lines := strings.Split(body, "\n")
	pending := map[string]string{}
	have := false
	add := func(v StreamVariant) {
		if len(out.Variants) >= streamReviewMaxVariants {
			out.Capped = true
			return
		}
		out.Variants = append(out.Variants, v)
	}
	attrs := func(line string) map[string]string {
		m := map[string]string{}
		for _, x := range hlsAttrRE.FindAllStringSubmatch(line, -1) {
			m[x[1]] = strings.Trim(x[2], `"`)
		}
		return m
	}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "#EXTINF"):
			// a media playlist: the manifest itself is the only variant
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			out.Format = "hls-master"
			pending, have = attrs(line), true
		case strings.HasPrefix(line, "#EXT-X-MEDIA:"):
			out.Format = "hls-master"
			m := attrs(line)
			if m["URI"] == "" {
				continue
			}
			k := strings.ToLower(m["TYPE"])
			if k == "closed-captions" {
				continue
			}
			add(StreamVariant{URL: resolveRef(base, m["URI"]), ID: m["NAME"], Kind: k, Language: m["LANGUAGE"], Codecs: m["CODECS"]})
		case line != "" && !strings.HasPrefix(line, "#") && have:
			bw, _ := strconv.Atoi(pending["AVERAGE-BANDWIDTH"])
			if bw == 0 {
				bw, _ = strconv.Atoi(pending["BANDWIDTH"])
			}
			add(StreamVariant{URL: resolveRef(base, line), Bandwidth: bw, Resolution: pending["RESOLUTION"], Codecs: pending["CODECS"], Kind: "mixed"})
			have = false
		}
	}
	if out.Format == "hls-media" && len(out.Variants) == 0 {
		if !strings.Contains(body, "#EXTINF") {
			return StreamReview{}, errors.New("This does not look like a playlist Sail can list")
		}
		out.Variants = []StreamVariant{{URL: resolveRef(base, base.String()), Kind: "mixed"}}
	}
	sort.SliceStable(out.Variants, func(i, j int) bool { return out.Variants[i].Bandwidth > out.Variants[j].Bandwidth })
	return out, nil
}

func parseDashReview(body string) (StreamReview, error) {
	var doc struct {
		Periods []struct {
			Sets []struct {
				MimeType    string `xml:"mimeType,attr"`
				ContentType string `xml:"contentType,attr"`
				Lang        string `xml:"lang,attr"`
				Codecs      string `xml:"codecs,attr"`
				Reps        []struct {
					ID        string `xml:"id,attr"`
					Bandwidth int    `xml:"bandwidth,attr"`
					Width     int    `xml:"width,attr"`
					Height    int    `xml:"height,attr"`
					Codecs    string `xml:"codecs,attr"`
					MimeType  string `xml:"mimeType,attr"`
				} `xml:"Representation"`
			} `xml:"AdaptationSet"`
		} `xml:"Period"`
	}
	dec := xml.NewDecoder(strings.NewReader(body))
	dec.Strict = true
	dec.Entity = nil
	if e := dec.Decode(&doc); e != nil {
		return StreamReview{}, errors.New("The manifest could not be read")
	}
	out := StreamReview{Format: "dash"}
	for _, p := range doc.Periods {
		for _, s := range p.Sets {
			for _, r := range s.Reps {
				if len(out.Variants) >= streamReviewMaxVariants {
					out.Capped = true
					break
				}
				mt := r.MimeType
				if mt == "" {
					mt = s.MimeType
				}
				kind := strings.ToLower(s.ContentType)
				if kind == "" {
					kind = strings.ToLower(strings.SplitN(mt, "/", 2)[0])
				}
				codecs := r.Codecs
				if codecs == "" {
					codecs = s.Codecs
				}
				res := ""
				if r.Width > 0 && r.Height > 0 {
					res = strconv.Itoa(r.Width) + "x" + strconv.Itoa(r.Height)
				}
				out.Variants = append(out.Variants, StreamVariant{ID: r.ID, Bandwidth: r.Bandwidth, Resolution: res, Codecs: codecs, Kind: kind, Language: s.Lang})
			}
		}
	}
	if len(out.Variants) == 0 {
		return StreamReview{}, errors.New("This does not look like a playlist Sail can list")
	}
	sort.SliceStable(out.Variants, func(i, j int) bool { return out.Variants[i].Bandwidth > out.Variants[j].Bandwidth })
	return out, nil
}

func httpsOnlyReviewClient() *http.Client {
	c := guardedHTTPClient()
	c.Jar = nil
	prev := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("redirect refused")
		}
		return prev(req, via)
	}
	return c
}

func reviewStreamManifest(ctx context.Context, client *http.Client, raw string) (StreamReview, error) {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return StreamReview{}, errors.New("Manifest review needs an https:// link without embedded passwords")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return StreamReview{}, errors.New("The manifest could not be read")
	}
	resp, e := client.Do(req)
	if e != nil {
		return StreamReview{}, errors.New("The manifest could not be read")
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, streamManifestLimit+1))
	if e != nil || resp.StatusCode != 200 || len(b) > streamManifestLimit {
		return StreamReview{}, errors.New("The manifest could not be read")
	}
	final := resp.Request.URL
	if final == nil || final.Scheme != "https" {
		return StreamReview{}, errors.New("The manifest could not be read")
	}
	review, e := parseStreamReview(string(b), final)
	if e != nil {
		return review, e
	}
	if review.Format == "hls-master" {
		checkReviewChildren(ctx, client, string(b), final, &review)
	}
	return review, nil
}

// checkReviewChildren reads up to streamReviewMaxChildChecks of the variant playlists a master names, one at a time with
// the same client (HTTPS only, public addresses only, same size cap), and counts how many declare protection. It never
// fails the review: a playlist it cannot read or is not allowed to read is simply not counted as checked.
func checkReviewChildren(ctx context.Context, client *http.Client, master string, base *url.URL, r *StreamReview) {
	kids, e := scanStreamManifest(master)
	if e != nil {
		return
	}
	// One shared budget for all child reads, inside the review's own deadline: not 8 separate timeouts.
	ctx, cancel := context.WithTimeout(ctx, streamReviewChildBudget)
	defer cancel()
	// A redirect from a child may not leave the manifest's host and port, so the same-origin rule holds for every hop.
	cc := *client
	prevRedirect := client.CheckRedirect
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !strings.EqualFold(req.URL.Host, base.Host) {
			return errors.New("redirect refused")
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}
	client = &cc
	seen := map[string]bool{}
	var urls []string
	for _, k := range kids {
		u, e := url.Parse(strings.TrimSpace(k))
		if e != nil {
			r.ChildTotal++
			continue
		}
		abs := base.ResolveReference(u).String()
		if seen[abs] {
			continue
		}
		seen[abs] = true
		r.ChildTotal++
		urls = append(urls, abs)
	}
	for _, abs := range urls {
		if r.ChildChecked >= streamReviewMaxChildChecks || ctx.Err() != nil {
			return
		}
		u, e := url.Parse(abs)
		if e != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
			continue
		}
		// Same host and port as the manifest only: a consent or a name lookup covers that one origin, never another site.
		if !strings.EqualFold(u.Host, base.Host) {
			continue
		}
		req, e := http.NewRequestWithContext(ctx, "GET", abs, nil)
		if e != nil {
			continue
		}
		resp, e := client.Do(req)
		if e != nil {
			continue
		}
		if resp.Request == nil || resp.Request.URL == nil || !strings.EqualFold(resp.Request.URL.Host, base.Host) || resp.Request.URL.Scheme != "https" {
			resp.Body.Close()
			continue
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, streamManifestLimit+1))
		resp.Body.Close()
		if e != nil || resp.StatusCode != 200 || len(b) > streamManifestLimit {
			continue
		}
		r.ChildChecked++
		if _, e := scanStreamManifest(string(b)); e == errStreamProtected {
			r.ChildProtected++
		} else if e != nil {
			r.ChildChecked--
		}
	}
}

var errManifestReviewProxy = errors.New("Manifest review connects directly and ignores the saved proxy. Choose Direct in Direct-file proxy settings first.")

// manifestReviewDirectAllowed: the review always connects directly, so it is refused while a saved proxy would otherwise apply:
// manual or system mode, and environment mode when a proxy variable is set. Only the Direct choice, or an environment with no
// proxy variables, lets it run, and the panel says it connects directly.
func manifestReviewDirectAllowed(p DownloadProxy) bool {
	switch p.Mode {
	case "direct":
		return true
	case "", "environment":
		for _, k := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "HTTP_PROXY", "http_proxy"} {
			if os.Getenv(k) != "" {
				return false
			}
		}
		return true
	}
	return false
}

var manifestReviewSlots = make(chan struct{}, 2)
