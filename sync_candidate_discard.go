package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
)

type syncCandidateDiscardEntry struct {
	Name     string
	Size     int64
	Mode     uint32
	Modified int64
}
type syncCandidateDiscardReview struct {
	ID, Token string
	Bytes     int64
	Files     int
}

var errSyncDiscardBusy = errors.New("Synchronization discard refused while work is active")
var errSyncDiscardUnexpected = errors.New("Synchronization retained stage requires manual inspection")
var errSyncDiscardChanged = errors.New("Synchronization retained stage changed since review")

var errSyncDiscardPartial = errors.New("Synchronization discard was partial; inspect the retained stage")

var syncCandidateStageNames = map[string]bool{"candidate.data": true, "incomplete.json": true, "failed-retained.json": true, "verified-bytes-needs-review.json": true}

func validSyncStageID(id string) bool {
	suffix := strings.TrimPrefix(id, "sync-candidate-stage-")
	return len(suffix) == 32 && suffix != id && strings.Trim(suffix, "0123456789abcdef") == ""
}

// No recursive deletion. Unknown files, nested directories and symlinks require
// manual review, never broad cleanup. Discard is still an explicit separate action.
func syncCandidateDiscardManifest(stage *os.Root) ([]syncCandidateDiscardEntry, int64, error) {
	d, e := stage.Open(".")
	if e != nil {
		return nil, 0, e
	}
	defer d.Close()
	entries, e := d.ReadDir(8)
	if e != nil && e != io.EOF {
		return nil, 0, e
	}
	if len(entries) > 4 {
		return nil, 0, errSyncDiscardUnexpected
	}
	out := make([]syncCandidateDiscardEntry, 0)
	var total int64
	for _, entry := range entries {
		if !syncCandidateStageNames[entry.Name()] {
			return nil, 0, errSyncDiscardUnexpected
		}
		info, e := stage.Lstat(entry.Name())
		if e != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > 1<<50 {
			return nil, 0, errSyncDiscardUnexpected
		}
		total += info.Size()
		out = append(out, syncCandidateDiscardEntry{Name: entry.Name(), Size: info.Size(), Mode: uint32(info.Mode()), Modified: info.ModTime().UnixNano()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, total, nil
}
func (a *App) reviewSyncCandidateDiscard(ctx context.Context, id string) (syncCandidateDiscardReview, error) {
	var out syncCandidateDiscardReview
	if !validSyncStageID(id) {
		return out, errors.New("Invalid synchronization stage")
	}
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return out, e
	}
	defer root.Close()
	info, e := root.Lstat(id)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return out, errors.New("Invalid synchronization stage")
	}
	stage, e := root.OpenRoot(id)
	if e != nil {
		return out, e
	}
	defer stage.Close()
	manifest, total, e := syncCandidateDiscardManifest(stage)
	if e != nil {
		return out, e
	}
	if e = ctx.Err(); e != nil {
		return out, e
	}
	return syncCandidateDiscardReview{ID: id, Token: settingsToken(manifest), Bytes: total, Files: len(manifest)}, nil
}
func (a *App) discardSyncCandidate(ctx context.Context, id, token, confirmation string) error {
	if !validSyncStageID(id) || confirmation != id {
		return errors.New("Confirm the exact synchronization stage ID to discard its retained files")
	}
	syncCandidateAllocationMu.Lock()
	defer syncCandidateAllocationMu.Unlock()
	a.mu.Lock()
	busy := len(a.syncChecks) > 0 || a.closing
	a.mu.Unlock()
	if busy {
		return errSyncDiscardBusy
	}
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return e
	}
	defer root.Close()
	before, e := root.Lstat(id)
	if e != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return errors.New("Invalid synchronization stage")
	}
	stage, e := root.OpenRoot(id)
	if e != nil {
		return e
	}
	defer stage.Close()
	opened, e := stage.Stat(".")
	if e != nil || !os.SameFile(before, opened) {
		return errSyncDiscardChanged
	}
	manifest, _, e := syncCandidateDiscardManifest(stage)
	if e != nil {
		return e
	}
	if token == "" || settingsToken(manifest) != token {
		return errSyncDiscardChanged
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// Authorization covers these exact fixed-name files in the anchored selected
	// stage, not any other path. Concurrent unknown insertions prevent final rmdir.
	for _, entry := range manifest {
		if e = stage.Remove(entry.Name); e != nil {
			return errSyncDiscardPartial
		}
	}
	now, e := root.Lstat(id)
	if e != nil || !os.SameFile(opened, now) {
		return errSyncDiscardPartial
	}
	if e = stage.Close(); e != nil {
		return errSyncDiscardPartial
	}
	if e = root.Remove(id); e != nil {
		return errSyncDiscardPartial
	}
	return nil
}
