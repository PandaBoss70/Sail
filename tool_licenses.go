package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// License text comes only from the same provider and selected release tag.
// It is HTTPS/tag pinned, not covered by the release archive's digest. Its local
// contents are included in the protected receipt alongside the executables.
func fetchToolLicenses(ctx context.Context, id string, r ToolRelease, dir string) error {
	if id == "ffmpeg" {
		return nil
	} // Gyan archive includes LICENSE and README.
	files := map[string]string{}
	switch id {
	case "m3u8dl":
		files["license"] = "LICENSE"
	case "deno":
		files["license"] = "LICENSE.md"
	case "yt-dlp":
		files["license"] = "LICENSE"
		files["third-party-licenses.txt"] = "THIRD_PARTY_LICENSES.txt"
	default:
		return errors.New("Unknown external tool")
	}
	if !stableToolTag(id, r.Version) {
		return errors.New("Invalid external tool release")
	}
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return errors.New("External tool license redirect refused")
	}}
	for local, remote := range files {
		url := "https://raw.githubusercontent.com/" + toolProviders[id] + "/" + r.Version + "/" + remote
		req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
		if e != nil {
			return e
		}
		resp, e := client.Do(req)
		if e != nil {
			return e
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return errors.New("External tool license unavailable")
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
		resp.Body.Close()
		if e != nil {
			return e
		}
		if len(b) == 0 || len(b) > 2<<20 {
			return errors.New("Invalid external tool license")
		}
		f, e := os.OpenFile(filepath.Join(dir, local), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(b)
		ce := f.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}
