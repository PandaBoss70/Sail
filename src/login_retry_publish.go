package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
)

// publishRetryStage publishes the file behind f, the retry's own exclusive stage handle, as final. The bytes are hashed
// through the handle, and the name final is given to that same inode with a non-replacing, handle-bound step, so a file
// swapped in at the stage name cannot be published and an existing final is never replaced. Nothing is removed by path:
// on Linux the stage name stays as another hard link to the published file, and on Windows the rename moves it.
// It reports whether final now names the file, so the caller never empties a file that has been published.
func (a *App) publishRetryStage(ctx context.Context, j *Job, f *os.File, final string) (linked bool, err error) {
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	h := sha256.New()
	n, err := io.Copy(h, &contextFileReader{ctx: ctx, r: f})
	if err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.Total >= 0 && n != j.Total {
		return false, io.ErrUnexpectedEOF
	}
	if e := ctx.Err(); e != nil {
		return false, e
	}
	if j.Status == "paused" || j.Status == "canceled" {
		return false, context.Canceled
	}
	// Only a file the user chose to overwrite at review is moved aside, and only now,
	// at publish; it is removed after the commit and put back if the link fails.
	backup := ""
	if a.overwriteApplies(j, final) {
		var e error
		if backup, e = moveAsideForOverwrite(final); e != nil {
			return false, e
		}
	}
	if e := linkStageNoReplace(f, final); e != nil {
		restoreMovedAside(backup, final)
		if errors.Is(e, os.ErrExist) {
			return false, fmt.Errorf("Destination already exists. The finished download was kept at %s", f.Name())
		}
		if isCrossDevice(e) {
			return false, fmt.Errorf("Could not publish by linking, which can happen when the temporary folder and the save folder are on different drives. The finished download was kept at %s", f.Name())
		}
		return false, fmt.Errorf("Could not publish without overwriting. The finished download was kept at %s and existing files were not changed: %w", f.Name(), e)
	}
	p := &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: fmt.Sprintf("%x", h.Sum(nil)), Size: n}
	if e := a.commitPublished(ctx, j, p); e != nil {
		return true, e // published, but not committed: the moved-aside old file stays for recovery
	}
	if backup != "" {
		os.Remove(backup)
	}
	return true, nil
}
