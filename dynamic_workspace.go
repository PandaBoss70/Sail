package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type dynamicWorkspaceOwner struct {
	Token      string
	PID        int
	CreatedUTC string
}

// Owner metadata is diagnostic. A permanent kernel-locked guard excludes live
// owners even when metadata is missing. Recovery remains explicit.
func ownDynamicWorkspace(dir string) (func() error, error) {
	return acquireDynamicWorkspace(dir, false)
}
func recoverAbandonedDynamicWorkspace(dir string) (func() error, error) {
	return acquireDynamicWorkspace(dir, true)
}
func acquireDynamicWorkspace(dir string, recoverAbandoned bool) (release func() error, result error) {
	if e := validateDynamicPlainPath(dir); e != nil {
		return nil, e
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	guardPath := filepath.Join(dir, ".sail-dynamic-guard")
	if e := validateDynamicPlainPath(guardPath); e != nil {
		return nil, e
	}
	guard, e := os.OpenFile(guardPath, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	stat, e := guard.Stat()
	if e != nil || !stat.Mode().IsRegular() {
		guard.Close()
		return nil, errors.New("Invalid dynamic workspace guard")
	}
	unlock, e := lockDynamicGuard(guard)
	if e != nil {
		guard.Close()
		return nil, fmt.Errorf("Dynamic workspace guard could not be acquired (another owner or filesystem locking failure): %w", e)
	}
	var closeOnce sync.Once
	var guardCloseError error
	closeGuard := func() error {
		closeOnce.Do(func() {
			guardCloseError = func() error {
				e := unlock()
				ce := guard.Close()
				if e != nil {
					return e
				}
				return ce
			}()
		})
		return guardCloseError
	}
	defer func() {
		if release == nil {
			closeGuard()
		}
	}()
	lock := filepath.Join(dir, ".sail-dynamic-locked")
	if recoverAbandoned {
		if stat, e := os.Lstat(lock); e == nil {
			// The cap limits new retained metadata, not recovery with no stale
			// record. Keep reading bounded even in a large workspace.
			folder, e := os.Open(dir)
			if e != nil {
				return nil, e
			}
			retained := 0
			for {
				entries, readError := folder.ReadDir(128)
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".sail-dynamic-abandoned-") {
						retained++
					}
				}
				if retained >= 64 {
					folder.Close()
					return nil, errors.New("Too many retained dynamic ownership records; review them before recovery")
				}
				if readError != nil {
					folder.Close()
					if readError != io.EOF {
						return nil, readError
					}
					break
				}
			}
			if !stat.IsDir() || stat.Mode()&os.ModeSymlink != 0 {
				return nil, errors.New("Invalid abandoned dynamic lock")
			}
			if e = os.Rename(lock, filepath.Join(dir, ".sail-dynamic-abandoned-"+randomID(16))); e != nil {
				return nil, e
			}
			if e = syncDynamicDirectory(dir); e != nil {
				return nil, e
			}
		} else if !os.IsNotExist(e) {
			return nil, e
		}
	}
	if e := os.Mkdir(lock, 0700); e != nil {
		if os.IsExist(e) {
			return nil, errors.New("Dynamic workspace is locked. Confirm no transfer is using it before recovery")
		}
		return nil, e
	}
	owner := dynamicWorkspaceOwner{Token: randomID(16), PID: os.Getpid(), CreatedUTC: time.Now().UTC().Format(time.RFC3339Nano)}
	data, e := json.Marshal(owner)
	if e != nil {
		return nil, e
	}
	path := filepath.Join(lock, "owner.json")
	file, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		os.Remove(lock)
		return nil, e
	}
	_, e = file.Write(data)
	if e == nil {
		e = file.Sync()
	}
	ce := file.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = syncDynamicDirectory(lock)
	}
	if e != nil {
		os.Remove(path)
		os.Remove(lock)
		return nil, e
	}
	return func() (result error) {
		defer func() {
			if e := closeGuard(); e != nil && result == nil {
				result = e
			}
		}()
		saved, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		var current dynamicWorkspaceOwner
		if e = json.Unmarshal(saved, &current); e != nil {
			return e
		}
		if current.Token != owner.Token {
			return errors.New("Dynamic workspace ownership changed. Lock was kept")
		}
		if e = os.Remove(path); e != nil {
			return e
		}
		if e = os.Remove(lock); e != nil {
			return e
		}
		return syncDynamicDirectory(dir)
	}, nil
}

// Explicit maintenance entry for a known persistent job. It recovers stale
// ownership records only, never edits manifests or starts network work. Each
// successful record recovery is retained even if a later folder is still live.
func recoverPersistentDynamicOwnership(manifestPath string) (result error) {
	controlRelease, e := recoverAbandonedDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return e
	}
	defer func() {
		if e := controlRelease(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return e
	}
	if dynamicPathsOverlap(filepath.Dir(manifestPath), value.Directory) {
		return errors.New("Keep control and data folders separate")
	}
	dataRelease, e := recoverAbandonedDynamicWorkspace(value.Directory)
	if e != nil {
		return e
	}
	defer func() {
		if e := dataRelease(); e != nil && result == nil {
			result = e
		}
	}()
	if value.Recovery != nil {
		destination := value.Recovery.Destination
		if e = validateDynamicPathSeparation(filepath.Dir(manifestPath), value.Directory, destination); e != nil {
			return e
		}
		destinationRelease, e := recoverAbandonedDynamicWorkspace(destination)
		if e != nil {
			return e
		}
		if e = destinationRelease(); e != nil {
			return e
		}
	}
	return nil
}
