package main

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var errStreamProtected = errors.New("This stream is protected. Sail does not decrypt protected streams.")
var errStreamUnchecked = errors.New("Sail could not read this stream's playlist to confirm it is not protected, so nothing was downloaded.")

const (
	streamManifestLimit = 2 << 20
	streamManifestFetch = 24
)

var hlsAttrRE = regexp.MustCompile(`([A-Z0-9-]+)=("[^"]*"|[^,]*)`)

// hlsKeyAllowed reports whether an #EXT-X-KEY or #EXT-X-SESSION-KEY line is ordinary HLS transport encryption:
// no encryption, or whole-segment AES-128 whose key is a plain address in the playlist (KEYFORMAT identity). Sample
// encryption and any other key format (FairPlay, Widevine, PlayReady and others) are rejected, as is anything unknown.
func hlsKeyAllowed(line string) bool {
	attrs := map[string]string{}
	for _, m := range hlsAttrRE.FindAllStringSubmatch(line, -1) {
		attrs[m[1]] = strings.Trim(m[2], `"`)
	}
	switch strings.ToUpper(attrs["METHOD"]) {
	case "NONE":
		return true
	case "AES-128":
		f := strings.ToLower(attrs["KEYFORMAT"])
		return f == "" || f == "identity"
	}
	return false
}

// scanStreamManifest reads a manifest and returns child playlist addresses to scan. It rejects protected content.
func scanStreamManifest(body string) (children []string, err error) {
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	trim := strings.TrimSpace(body)
	if strings.HasPrefix(trim, "<") {
		// DASH: a ContentProtection element at any depth, in any namespace prefix, means encrypted media (CENC or a licence
		// system). Elements are matched by local name from the decoded XML. A manifest that does not decode is not accepted.
		protected, e := dashDeclaresProtection(trim)
		if e != nil {
			return nil, errStreamUnchecked
		}
		if protected {
			return nil, errStreamProtected
		}
		return nil, nil
	}
	if !strings.HasPrefix(trim, "#EXTM3U") {
		return nil, errStreamUnchecked
	}
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "#EXT-X-KEY:"), strings.HasPrefix(line, "#EXT-X-SESSION-KEY:"):
			if !hlsKeyAllowed(line) {
				return nil, errStreamProtected
			}
		case strings.HasPrefix(line, "#EXT-X-MEDIA:"), strings.HasPrefix(line, "#EXT-X-I-FRAME-STREAM-INF:"):
			if m := regexp.MustCompile(`URI="([^"]+)"`).FindStringSubmatch(line); m != nil {
				children = append(children, m[1])
			}
		case line != "" && !strings.HasPrefix(line, "#") && strings.Contains(strings.ToLower(strings.SplitN(line, "?", 2)[0]), ".m3u8"):
			children = append(children, line)
		}
	}
	return children, nil
}

// checkStreamProtection fetches the manifest and each playlist it points to (at most streamManifestFetch) and fails
// closed: a protected playlist, an unreadable one, or too many to check all refuse the download. This is a check of
// what the playlists say at this moment. It is not a guarantee about content the source serves later.
func checkStreamProtection(ctx context.Context, client *http.Client, raw string, referrer string) error {
	queue := []string{raw}
	seen := map[string]bool{}
	for fetched := 0; len(queue) > 0; {
		next := queue[0]
		queue = queue[1:]
		if seen[next] {
			continue
		}
		seen[next] = true
		if fetched++; fetched > streamManifestFetch {
			return errStreamUnchecked
		}
		if validateURL(next) != nil {
			return errStreamUnchecked
		}
		req, e := http.NewRequestWithContext(ctx, "GET", next, nil)
		if e != nil {
			return errStreamUnchecked
		}
		if referrer != "" && validateURL(referrer) == nil {
			req.Header.Set("Referer", referrer)
		}
		resp, e := client.Do(req)
		if e != nil {
			return errStreamUnchecked
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, streamManifestLimit+1))
		resp.Body.Close()
		if e != nil || resp.StatusCode != 200 || len(b) > streamManifestLimit {
			return errStreamUnchecked
		}
		kids, e := scanStreamManifest(string(b))
		if e != nil {
			return e
		}
		base, _ := url.Parse(next)
		for _, k := range kids {
			u, e := url.Parse(k)
			if e != nil {
				return errStreamUnchecked
			}
			queue = append(queue, base.ResolveReference(u).String())
		}
	}
	return nil
}

func dashDeclaresProtection(body string) (bool, error) {
	dec := xml.NewDecoder(strings.NewReader(body))
	dec.Strict = true
	dec.Entity = nil
	root := false
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if se, ok := tok.(xml.StartElement); ok {
			if !root {
				root = true
				if !strings.EqualFold(se.Name.Local, "MPD") {
					return false, errors.New("not a DASH manifest")
				}
			}
			if strings.EqualFold(se.Name.Local, "ContentProtection") {
				return true, nil
			}
		}
	}
}
