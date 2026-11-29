package main

import (
	"context"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type dynamicStorageEntry struct {
	Path, Kind string
	Bytes      int64
	Missing    bool
}
type dynamicStorageInventory struct {
	Entries       []dynamicStorageEntry
	ObservedBytes int64
	Files         int
	Incomplete    bool
}

// Read-only accounting, not deletion authority. Bounds traversal and does not
// follow links. A retained folder can change outside this job, so totals are
// observed estimates. Missing retained sources are recorded, not recreated.
func inspectPersistentDynamicStorage(ctx context.Context, manifestPath string) (inventory dynamicStorageInventory, result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return inventory, e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return inventory, e
	}
	seen := map[string]bool{}
	var scan func(string, string, int) error
	scan = func(path, kind string, depth int) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		path = filepath.Clean(path)
		if seen[path] {
			return nil
		}
		seen[path] = true
		if len(inventory.Entries) >= 10000 || depth > 16 {
			inventory.Incomplete = true
			return nil
		}
		if e := validateDynamicPlainPath(filepath.Dir(path)); e != nil {
			inventory.Incomplete = true
			inventory.Entries = append(inventory.Entries, dynamicStorageEntry{Path: path, Kind: "unsafe-ancestor-not-followed"})
			return nil
		}
		info, e := os.Lstat(path)
		if os.IsNotExist(e) {
			inventory.Entries = append(inventory.Entries, dynamicStorageEntry{Path: path, Kind: kind, Missing: true})
			return nil
		}
		if e != nil {
			return e
		}
		entry := dynamicStorageEntry{Path: path, Kind: kind}
		if info.Mode().IsRegular() {
			entry.Bytes = info.Size()
			if entry.Bytes > math.MaxInt64-inventory.ObservedBytes {
				inventory.Incomplete = true
				inventory.ObservedBytes = math.MaxInt64
			} else {
				inventory.ObservedBytes += entry.Bytes
			}
			inventory.Files++
		} else if info.Mode()&os.ModeSymlink != 0 {
			entry.Kind = "link-not-followed"
		}
		inventory.Entries = append(inventory.Entries, entry)
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if e = validateDynamicPlatformComponent(path); e != nil {
			inventory.Incomplete = true
			return nil
		}
		directory, e := os.Open(path)
		if e != nil {
			return e
		}
		defer directory.Close()
		for {
			entries, e := directory.ReadDir(128)
			for _, item := range entries {
				if len(inventory.Entries) >= 10000 {
					inventory.Incomplete = true
					return nil
				}
				if e := scan(filepath.Join(path, item.Name()), kind, depth+1); e != nil {
					return e
				}
			}
			if e != nil {
				if e == io.EOF {
					return nil
				}
				return e
			}
		}
	}
	// Current source and retained trees are accounted without classifying every
	// file as safe to delete. Metadata locks/unknown files stay in these totals.
	if e = scan(filepath.Dir(manifestPath), "control-metadata", 0); e != nil {
		return inventory, e
	}
	if e = scan(value.Directory, "current-workspace", 0); e != nil {
		return inventory, e
	}
	for _, path := range value.RetainedRecoveryDirectories {
		if e = validateDynamicPlainPath(path); e != nil {
			inventory.Incomplete = true
			inventory.Entries = append(inventory.Entries, dynamicStorageEntry{Path: path, Kind: "unsafe-path-not-followed"})
			continue
		}
		if e = scan(path, "retained-recovery", 0); e != nil {
			return inventory, e
		}
	}
	if value.Recovery != nil {
		if e = scan(value.Recovery.Destination, "pending-recovery", 0); e != nil {
			return inventory, e
		}
	}
	if value.Assembly != nil {
		if e = scan(value.Assembly.Staged, "assembly-stage", 0); e != nil {
			return inventory, e
		}
	}
	if value.Publication != nil {
		for _, path := range []string{value.Publication.Staged, value.Publication.Final} {
			if e = scan(path, "publication", 0); e != nil {
				return inventory, e
			}
		}
	}
	for _, record := range value.RetainedPublications {
		for _, path := range []string{record.Staged, record.Final} {
			if e = scan(path, "retained-publication", 0); e != nil {
				return inventory, e
			}
		}
	}
	// Look in each known output folder, including historical bindings. These
	// names are only candidates. No receipt or deletion authority is inferred.
	outputs := []string{value.PlannedFinal}
	if value.Publication != nil {
		outputs = append(outputs, value.Publication.Final)
	}
	if value.Assembly != nil {
		outputs = append(outputs, value.Assembly.Final)
	}
	for _, record := range value.RetainedPublications {
		outputs = append(outputs, record.Final)
	}
	folders := map[string]bool{}
	budget := 1000
	for _, final := range outputs {
		if final == "" {
			continue
		}
		directory := filepath.Clean(filepath.Dir(final))
		if folders[directory] {
			continue
		}
		folders[directory] = true
		if budget == 0 {
			inventory.Incomplete = true
			continue
		}
		if e := ctx.Err(); e != nil {
			return inventory, e
		}
		if e := validateDynamicPlainPath(directory); e != nil {
			inventory.Incomplete = true
			continue
		}
		folder, e := os.Open(directory)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return inventory, e
		}
		entries, readError := folder.ReadDir(budget + 1)
		closeError := folder.Close()
		if readError != nil && readError != io.EOF {
			return inventory, readError
		}
		if closeError != nil {
			return inventory, closeError
		}
		if len(entries) > budget {
			inventory.Incomplete = true
			entries = entries[:budget]
		}
		budget -= len(entries)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".sail-dynamic-publishing-") {
				path := filepath.Join(directory, entry.Name())
				if !seen[path] {
					if e := scan(path, "unowned-stage-candidate-not-deletable", 0); e != nil {
						return inventory, e
					}
				}
			}
		}
	}
	return inventory, nil
}
