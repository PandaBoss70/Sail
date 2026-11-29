package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type ToolPackageReceipt struct {
	Group, Version, Asset, SHA256, URL string
	Files                              map[string]string
}

func toolFileHash(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, io.LimitReader(f, (256<<20)+1)); e != nil {
		return "", e
	}
	st, e := f.Stat()
	if e != nil || st.Size() > 256<<20 {
		return "", errors.New("Managed tool file exceeds size limit")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func writeToolPackageReceipt(group string, release ToolRelease, dir string) error {
	if toolProviders[group] == "" || !validManagedPackageID(release.SHA256) || !stableToolTag(group, release.Version) || !trustedToolAssetURL(release.URL, toolProviders[group]) {
		return errors.New("Invalid managed tool receipt")
	}
	receipt := ToolPackageReceipt{group, release.Version, release.Asset, release.SHA256, release.URL, map[string]string{}}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	if len(entries) > 50 {
		return errors.New("Too many managed tool files")
	}
	for _, entry := range entries {
		if entry.Name() == "receipt.dpapi" {
			return errors.New("Managed tool receipt already exists")
		}
		p := filepath.Join(dir, entry.Name())
		if e = rejectToolReparse(p); e != nil {
			return e
		}
		st, e := os.Lstat(p)
		if e != nil || !st.Mode().IsRegular() {
			return errors.New("Invalid managed tool file")
		}
		hash, e := toolFileHash(p)
		if e != nil {
			return e
		}
		receipt.Files[entry.Name()] = hash
	}
	data, e := json.Marshal(receipt)
	if e != nil {
		return e
	}
	protected, e := protectLocal(data)
	if e != nil {
		return e
	}
	f, e := os.OpenFile(filepath.Join(dir, "receipt.dpapi"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(protected)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		os.Remove(filepath.Join(dir, "receipt.dpapi"))
	}
	return e
}
func verifyToolPackageReceipt(group, id, dir string) error {
	if !validManagedPackageID(id) || toolProviders[group] == "" {
		return errors.New("Invalid managed tool receipt")
	}
	path := filepath.Join(dir, "receipt.dpapi")
	if e := rejectToolReparse(path); e != nil {
		return e
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	data, e := io.ReadAll(io.LimitReader(f, 65537))
	f.Close()
	if e != nil || len(data) > 65536 {
		return errors.New("Invalid managed tool receipt")
	}
	data, e = unprotectLocal(data)
	if e != nil {
		return errors.New("Managed tool receipt could not be verified")
	}
	var receipt ToolPackageReceipt
	if json.Unmarshal(data, &receipt) != nil || receipt.Group != group || receipt.SHA256 != id || !stableToolTag(group, receipt.Version) || !trustedToolAssetURL(receipt.URL, toolProviders[group]) || len(receipt.Files) == 0 || len(receipt.Files) > 50 {
		return errors.New("Invalid managed tool receipt")
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	if len(entries) != len(receipt.Files)+1 {
		return errors.New("Managed tool package contents changed")
	}
	for name, wanted := range receipt.Files {
		if name == "receipt.dpapi" || name != strings.ToLower(name) || !safeToolPathPart(name) || strings.ContainsAny(name, "/\\") || !validManagedPackageID(wanted) {
			return errors.New("Invalid managed tool receipt")
		}
		p := filepath.Join(dir, name)
		if e := rejectToolReparse(p); e != nil {
			return e
		}
		st, e := os.Lstat(p)
		if e != nil || !st.Mode().IsRegular() {
			return errors.New("Invalid managed tool file")
		}
		got, e := toolFileHash(p)
		if e != nil {
			return e
		}
		if got != wanted {
			return errors.New("Managed tool package contents changed")
		}
	}
	return nil
}
