package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type syncCandidateCopyJournal struct {
	Version                                               int
	ID, StageID, Folder, Temporary, Final, Status, SHA256 string
	Size                                                  int64
}
type syncCandidateCopyInspection struct {
	ID, StageID, Status, Final, Temporary string
	Size                                  int64
	Token                                 string
}

func readSyncCopyJournal(root *os.Root, name string) (syncCandidateCopyJournal, error) {
	var r syncCandidateCopyJournal
	bad := errors.New("Separate copy record needs manual inspection")
	info, e := root.Lstat(name)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return r, bad
	}
	f, e := root.Open(name)
	if e != nil {
		return r, bad
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil || len(raw) > 16384 {
		return r, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var extra interface{}
	if d.Decode(&r) != nil || d.Decode(&extra) != io.EOF || r.Version != 1 || len(r.ID) != 32 || strings.Trim(r.ID, "0123456789abcdef") != "" || name != "sync-copy-"+r.ID+".json" || !validSyncStageID(r.StageID) || r.Temporary != ".sail-candidate-copy-"+r.ID || safeName(r.Final) != r.Final || r.Final == "" || filepath.Base(r.Final) != r.Final || !filepath.IsAbs(r.Folder) || filepath.Clean(r.Folder) != r.Folder || r.Status != "copy-may-be-partial" || r.Size < 0 || r.Size > 1<<50 {
		return r, bad
	}
	digest, e := hex.DecodeString(r.SHA256)
	if e != nil || len(digest) != 32 || hex.EncodeToString(digest) != r.SHA256 {
		return r, bad
	}
	return r, nil
}

// Explicit read-only reconciliation, including whole-copy hashing. Records live
// independently of retained source stages, so discarding a stage never orphans
// an external partial. A matching visible final is not crash-durability proof.
func (a *App) inspectSyncCandidateCopies(ctx context.Context) ([]syncCandidateCopyInspection, error) {
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	dir, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	out := make([]syncCandidateCopyInspection, 0)
	visited := 0
	for {
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			visited++
			if visited > 4096 {
				return out, errors.New("Separate copy inspection entry limit reached; earlier results remain available")
			}
			if !strings.HasPrefix(entry.Name(), "sync-copy-") {
				continue
			}
			if len(out) >= 128 {
				return out, errors.New("Separate copy inspection is limited; remove reviewed tracking records and inspect again")
			}
			item := syncCandidateCopyInspection{ID: entry.Name(), Status: "copy-record-unknown", Size: -1}
			record, err := readSyncCopyJournal(root, entry.Name())
			if err != nil {
				out = append(out, item)
				continue
			}
			item.ID = record.ID
			item.StageID = record.StageID
			item.Final = filepath.Join(record.Folder, record.Final)
			item.Temporary = filepath.Join(record.Folder, record.Temporary)
			item.Token = settingsToken(record)
			if validateDynamicPlainPath(record.Folder) != nil || dynamicPathsOverlap(a.dir, record.Folder) {
				out = append(out, item)
				continue
			}
			destination, err := os.OpenRoot(record.Folder)
			if err != nil {
				out = append(out, item)
				continue
			}
			temp, tempErr := destination.Lstat(record.Temporary)
			final, finalErr := destination.Lstat(record.Final)
			if os.IsNotExist(tempErr) && finalErr == nil && final.Mode().IsRegular() && final.Size() == record.Size {
				f, err := destination.Open(record.Final)
				if err == nil {
					opened, er := f.Stat()
					if er == nil && os.SameFile(final, opened) {
						sum, n, er := syncCandidateDigestFile(ctx, f)
						if er == nil && sum == record.SHA256 && n == record.Size {
							item.Status = "copy-visible-hash-matches"
							item.Size = n
						}
					}
					f.Close()
				}
			}
			if os.IsNotExist(finalErr) && tempErr == nil && temp.Mode().IsRegular() {
				item.Status = "copy-partial-retained"
				item.Size = temp.Size()
			}
			if os.IsNotExist(finalErr) && os.IsNotExist(tempErr) {
				item.Status = "copy-files-absent"
				item.Size = 0
			}
			destination.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out = append(out, item)
		}
		if readErr == io.EOF {
			return out, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}

// Forget only a specific independently reviewed tracking record. Never touches
// destination files, so a user may retain the copy or manage uncertain partials
// manually. Explicit acknowledgement prevents silent orphaning of tracked data.
func (a *App) forgetSyncCandidateCopy(ctx context.Context, id, token, confirmation string) error {
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" || confirmation != id {
		return errors.New("Confirm exact copy ID to forget tracking only; destination files will remain")
	}
	syncCandidateAllocationMu.Lock()
	defer syncCandidateAllocationMu.Unlock()
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return e
	}
	defer root.Close()
	name := "sync-copy-" + id + ".json"
	record, e := readSyncCopyJournal(root, name)
	if e != nil || token == "" || settingsToken(record) != token {
		return errors.New("Separate copy record changed; inspect again")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return root.Remove(name)
}

// Count only, never opens external destination files or hashes bytes.
func (a *App) countSyncCandidateCopyRecords(ctx context.Context) (int, error) {
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return 0, e
	}
	defer root.Close()
	dir, e := root.Open(".")
	if e != nil {
		return 0, e
	}
	defer dir.Close()
	count, visited := 0, 0
	for {
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			visited++
			if strings.HasPrefix(entry.Name(), "sync-copy-") {
				count++
			}
			if visited >= 4096 {
				return count, errors.New("Separate copy record count entry limit reached")
			}
			if count >= 100 {
				return count, nil
			}
		}
		if ctx.Err() != nil {
			return count, ctx.Err()
		}
		if readErr == io.EOF {
			return count, nil
		}
		if readErr != nil {
			return count, readErr
		}
	}
}

type syncCopyUnknownForgetReview struct {
	Name, Token string
	Size        int64
	Warning     string
}

// Unknown records are never interpreted as destinations. Only their exact plain
// file may be removed after metadata review; directories/symlinks stay manual.
func (a *App) reviewUnknownSyncCopyRecord(name string) (syncCopyUnknownForgetReview, error) {
	var out syncCopyUnknownForgetReview
	if filepath.Base(name) != name || !strings.HasPrefix(name, "sync-copy-") || len(name) > 160 {
		return out, errors.New("Invalid separate copy tracking name")
	}
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return out, e
	}
	defer root.Close()
	if _, err := readSyncCopyJournal(root, name); err == nil {
		return out, errors.New("Valid copy tracking requires full destination path and status review")
	}
	info, e := root.Lstat(name)
	if e != nil || !info.Mode().IsRegular() {
		return out, errors.New("Unknown tracking entry requires manual inspection")
	}
	signature := settingsToken([]interface{}{name, info.Size(), info.ModTime().UnixNano(), info.Mode()})
	return syncCopyUnknownForgetReview{Name: name, Token: signature, Size: info.Size(), Warning: "Unknown tracking may be the only reference to an external partial. Inspect this record manually before forgetting. No destination files will be removed."}, nil
}
func (a *App) forgetUnknownSyncCopyRecord(name, token, confirmation string) error {
	if confirmation != name {
		return errors.New("Confirm the exact tracking filename to forget it only")
	}
	syncCandidateAllocationMu.Lock()
	defer syncCandidateAllocationMu.Unlock()
	review, e := a.reviewUnknownSyncCopyRecord(name)
	if e != nil || token == "" || token != review.Token {
		return errors.New("Unknown tracking entry changed; inspect again")
	}
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return e
	}
	defer root.Close()
	return root.Remove(name)
}

// This preview is mandatory before any future API exposes tracking-only forget.
func (a *App) reviewSyncCopyForget(ctx context.Context, id string) (syncCandidateCopyInspection, error) {
	items, e := a.inspectSyncCandidateCopies(ctx)
	for _, item := range items {
		if item.ID == id && item.Token != "" {
			return item, nil
		}
	}
	if e != nil {
		return syncCandidateCopyInspection{}, e
	}
	return syncCandidateCopyInspection{}, errors.New("Separate copy tracking needs manual inspection")
}
