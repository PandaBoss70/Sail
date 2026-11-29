package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// A baseline records bytes explicitly selected by a future user-reviewed setup.
// It is not inferred ownership and never authorizes overwriting by itself.
type sailSyncBaseline struct {
	Version       int
	Final, SHA256 string
	Identity      sailSyncIdentity
}

func validSyncBaseline(v sailSyncBaseline) bool {
	if v.Version != 1 || !filepath.IsAbs(v.Final) || filepath.Clean(v.Final) != v.Final || len(v.Final) > 4096 || !validSyncIdentity(v.Identity) || len(v.SHA256) != 64 {
		return false
	}
	b, e := hex.DecodeString(v.SHA256)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == v.SHA256
}
func verifySailSyncBaseline(ctx context.Context, v sailSyncBaseline) error {
	bad := errors.New("Synchronization baseline needs review; existing files were kept")
	if !validSyncBaseline(v) {
		return bad
	}
	before, e := os.Lstat(v.Final)
	if e != nil || !before.Mode().IsRegular() || before.Size() != v.Identity.Size {
		return bad
	}
	f, e := openSyncBaselineFile(v.Final)
	if e != nil {
		return bad
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) || opened.Size() != v.Identity.Size {
		return bad
	}
	h := sha256.New()
	n, e := io.Copy(h, &contextFileReader{ctx: ctx, r: f})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e != nil || n != v.Identity.Size || hex.EncodeToString(h.Sum(nil)) != v.SHA256 {
		return bad
	}
	after, e := os.Lstat(v.Final)
	if e != nil || !os.SameFile(opened, after) {
		return bad
	}
	return nil
}

// Check-only result never grants replacement authority. Reverify local bytes
// after the network check so a changed local file cannot be called current.
type sailSyncCheckResult struct {
	Changed bool
	Current sailSyncIdentity
}
