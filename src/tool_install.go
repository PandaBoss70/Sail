package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// installPackage adds immutable verified files only. It never changes active.json.
// The caller resolves this release from the provider catalog, not a UI-supplied URL.
func (r *ToolRegistry) installPackage(ctx context.Context, group string, release ToolRelease) (string, error) {
	return r.installPackageWith(ctx, group, release, prepareVerifiedToolPackage)
}
func (r *ToolRegistry) installPackageWith(ctx context.Context, group string, rel ToolRelease, prepare func(context.Context, string, ToolRelease, string, string) error) (string, error) {
	if toolProviders[group] == "" || !validManagedPackageID(rel.SHA256) || !stableToolTag(group, rel.Version) || !trustedToolAssetURL(rel.URL, toolProviders[group]) {
		return "", errors.New("Invalid external tool release")
	}
	r.installMu.Lock()
	defer r.installMu.Unlock()
	parent := filepath.Join(r.root, "packages", group)
	for _, p := range []string{r.root, filepath.Join(r.root, "packages"), parent} {
		if _, e := os.Lstat(p); e == nil {
			if e = rejectToolReparse(p); e != nil {
				return "", e
			}
		} else if !os.IsNotExist(e) {
			return "", e
		}
	}

	if e := os.MkdirAll(parent, 0700); e != nil {
		return "", e
	}
	// Check every parent again after creation and before creating staging files.
	for _, p := range []string{r.root, filepath.Join(r.root, "packages"), parent} {
		if e := rejectToolReparse(p); e != nil {
			return "", e
		}
	}
	// Staging is private to this serialized group install. A crash can leave only
	// these uncommitted directories; committed hash directories are never removed.
	entries, e := os.ReadDir(parent)
	if e != nil {
		return "", e
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".stage-") {
			p := filepath.Join(parent, entry.Name())
			if e = rejectToolReparse(p); e != nil {
				return "", e
			}
			if !entry.IsDir() {
				return "", errors.New("Invalid tool staging directory")
			}
			if e = os.RemoveAll(p); e != nil {
				return "", e
			}
		}
	}
	dest := filepath.Join(parent, rel.SHA256)
	if _, e := os.Lstat(dest); e == nil {
		if e = r.validatePackagePath(group, rel.SHA256); e != nil {
			return "", e
		}
		if verifyToolPackageReceipt(group, rel.SHA256, dest) == nil && validateManagedToolDirectory(group, dest) == nil {
			return rel.SHA256, nil
		}
		// The folder exists but a file is missing or changed. Move it aside (nothing is deleted) and install a fresh verified copy.
		aside := filepath.Join(parent, ".damaged-"+strconv.FormatInt(time.Now().UnixNano(), 10))
		if e = os.Rename(dest, aside); e != nil {
			return "", errors.New("A damaged tool folder could not be replaced. Close other programs that use it and try again")
		}
		sailLogC("TOOLS", "damaged %s package moved aside before a fresh install", group)
	} else if !os.IsNotExist(e) {
		return "", e
	}
	if rel.Size <= 0 || rel.Size > 512<<20 {
		return "", errors.New("Invalid external tool package size")
	}
	// Two compressed copies plus the extraction cap and a safety margin.
	if e := ensureToolDiskSpace(parent, uint64(2*rel.Size)+(1<<30)+(64<<20)); e != nil {
		return "", e
	}
	stage, e := os.MkdirTemp(parent, ".stage-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(stage)
	p := filepath.Join(stage, "package")
	if e = prepare(ctx, group, rel, filepath.Join(stage, "archive"), p); e != nil {
		return "", e
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	if e = verifyToolPackageReceipt(group, rel.SHA256, p); e != nil {
		return "", e
	}
	if e = validateManagedToolDirectory(group, p); e != nil {
		return "", e
	}
	if e = rejectToolReparse(parent); e != nil {
		return "", e
	}
	if _, e = os.Lstat(dest); !os.IsNotExist(e) {
		return "", errors.New("Managed tool destination already exists")
	}
	if e = os.Rename(p, dest); e != nil {
		return "", e
	}
	return rel.SHA256, nil
}
