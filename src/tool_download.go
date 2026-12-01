package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

func trustedToolDownloadRedirect(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.User == nil && (u.Host == "github.com" || u.Host == "release-assets.githubusercontent.com" || u.Host == "objects.githubusercontent.com")
}

// The caller supplies an asset recovered from the provider catalog, never a
// client-supplied URL or digest. Downloading does not activate the package.
func downloadToolAsset(ctx context.Context, id string, r ToolRelease, destination string) error {
	repo := toolProviders[id]
	if repo == "" || !trustedToolAssetURL(r.URL, repo) || !stableToolTag(id, r.Version) || r.Size <= 0 || r.Size > 512<<20 {
		return errors.New("Invalid external tool release")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", r.URL, nil)
	if e != nil {
		return e
	}
	req.Header.Set("User-Agent", "Sail-Tool-Manager")
	req.Header.Set("Accept-Encoding", "identity")
	client := &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 5 || !trustedToolDownloadRedirect(next.URL.String()) || next.URL.Host == "github.com" && !trustedToolAssetURL(next.URL.String(), repo) {
			return errors.New("Untrusted external tool download redirect")
		}
		return nil
	}}
	resp, e := client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("External tool download failed")
	}
	if resp.ContentLength > 0 && resp.ContentLength != r.Size {
		return errors.New("External tool package size changed")
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return errors.New("Unexpected external tool content encoding")
	}
	return saveToolDownload(toolProgressReader{resp.Body, id}, destination, r.Size)
}
func saveToolDownload(reader io.Reader, destination string, size int64) error {
	if size <= 0 || size > 512<<20 {
		return errors.New("Invalid external tool package size")
	}
	f, e := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(destination)
		}
	}()
	n, e := io.Copy(f, io.LimitReader(reader, size+1))
	if e != nil {
		return e
	}
	if n != size {
		return errors.New("External tool package size changed")
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	ok = true
	return nil
}

// The only combined entry point for eventual manager installation. No downloaded
// executable may be probed or selected before this returns successfully.
func prepareVerifiedToolPackage(ctx context.Context, id string, r ToolRelease, archive, destination string) error {
	if e := downloadToolAsset(ctx, id, r, archive); e != nil {
		return e
	}
	defer os.Remove(archive)
	if e := stageToolPackageContext(ctx, id, archive, destination, r.SHA256); e != nil {
		return e
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(destination)
		}
	}()
	if e := fetchToolLicenses(ctx, id, r, destination); e != nil {
		return e
	}
	if e := validateManagedToolDirectory(id, destination); e != nil {
		return e
	}
	if e := writeToolPackageReceipt(id, r, destination); e != nil {
		return e
	}
	ok = true
	return nil
}
