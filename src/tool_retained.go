package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type RetainedToolRelease struct{ Version, Package string }

func (r *ToolRegistry) retained(group string) []RetainedToolRelease {
	out := []RetainedToolRelease{}
	if toolProviders[group] == "" {
		return out
	}
	entries, e := os.ReadDir(filepath.Join(r.root, "packages", group))
	if e != nil {
		return out
	}
	for _, entry := range entries {
		id := entry.Name()
		if !validManagedPackageID(id) || !entry.IsDir() {
			continue
		}
		dir := filepath.Join(r.root, "packages", group, id)
		if r.validatePackagePath(group, id) != nil || verifyToolPackageReceipt(group, id, dir) != nil || validateManagedToolDirectory(group, dir) != nil {
			continue
		}
		b, e := os.ReadFile(filepath.Join(dir, "receipt.dpapi"))
		if e != nil {
			continue
		}
		b, e = unprotectLocal(b)
		if e != nil {
			continue
		}
		var receipt ToolPackageReceipt
		if json.Unmarshal(b, &receipt) != nil {
			continue
		}
		out = append(out, RetainedToolRelease{receipt.Version, id})
	}
	return out
}
