package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// A durable publish intent binds an exact path to verified bytes. It permits
// recovery after the no-overwrite link succeeds but the completed state does not.
type FilePublishReceipt struct {
	Source, Staged, Final, SHA256 string
	Size                          int64
	DateRequested                 bool `json:",omitempty"` // a server date was to be applied through the handle before publishing
	Intent                        bool `json:",omitempty"` // handle-bound publish: saved before the visible step, so Final may not exist yet
}

func fileDigest(ctx context.Context, path string) (string, int64, error) {
	before, e := os.Lstat(path)
	if e != nil {
		return "", 0, e
	}
	if !before.Mode().IsRegular() {
		return "", 0, errors.New("Finalization requires a regular file")
	}
	f, e := os.Open(path)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return "", 0, e
	}
	if !st.Mode().IsRegular() {
		return "", 0, errors.New("Finalization requires a regular file")
	}
	h := sha256.New()
	n, e := io.Copy(h, &contextFileReader{ctx: ctx, r: f})
	return hex.EncodeToString(h.Sum(nil)), n, e
}

type contextFileReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextFileReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}

// overwriteApplies reports whether the user's Overwrite choice covers publishing to final: the
// choice was made for the regular file at this job's own destination, so it never authorizes
// replacing some other path a later step happens to publish to.
func (a *App) overwriteApplies(j *Job, final string) bool {
	return j.OverwriteDestination && filepath.Clean(final) == filepath.Clean(filepath.Join(a.jobFolder(j), j.Name))
}

// moveAsideForOverwrite renames the existing regular file at final to a unique sibling name, at
// publish time only, and returns that name. Nothing is deleted: the caller removes the moved-aside
// file only after the new file is published and committed, and renames it back if publishing
// fails. An absent final is not an error and returns "".
func moveAsideForOverwrite(final string) (string, error) {
	info, e := os.Lstat(final)
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("Destination already exists. Existing files and temporary data were kept")
	}
	backup := final + ".sail-replaced-" + randomHex(6)
	if _, e := os.Lstat(backup); e == nil {
		return "", errors.New("Destination already exists. Existing files and temporary data were kept")
	} else if !os.IsNotExist(e) {
		return "", e
	}
	if e := os.Rename(final, backup); e != nil {
		return "", e
	}
	return backup, nil
}

// restoreMovedAside puts a moved-aside file back when publishing failed and nothing took its
// place. Best effort: if the destination is occupied again, the moved-aside file stays where it
// is rather than replacing anything.
func restoreMovedAside(backup, final string) {
	if backup == "" {
		return
	}
	if _, e := os.Lstat(final); os.IsNotExist(e) {
		os.Rename(backup, final)
	}
}

func verifyPublished(ctx context.Context, path string, p *FilePublishReceipt) error {
	sum, n, e := fileDigest(ctx, path)
	if e != nil {
		return e
	}
	if n != p.Size || sum != p.SHA256 {
		return errors.New("Final file differs from the saved publish receipt. Existing files were kept")
	}
	return nil
}
func (a *App) commitPublished(ctx context.Context, j *Job, p *FilePublishReceipt) error {
	// Caller holds a.mu, which makes pause/cancel and publish one transition.
	if e := ctx.Err(); e != nil {
		return e
	}
	if j.Status == "paused" || j.Status == "canceled" {
		return context.Canceled
	}
	old := *j
	j.Status = "complete"
	j.OverwriteDestination = false                              // the Overwrite choice was consumed by this publish
	j.ResumeWarning, j.PartState, j.SegmentState = "", nil, nil // a finished download has nothing left to resume
	j.Done = p.Size
	j.Total = p.Size
	j.PublishReceipt = p
	if e := a.save(); e != nil {
		*j = old
		return e
	}
	return nil
}

// Returns true only after exact receipt verification and durable completed state.
func (a *App) recoverPublished(ctx context.Context, j *Job) (bool, error) {
	a.mu.Lock()
	p := j.PublishReceipt
	a.mu.Unlock()
	if p == nil {
		return false, nil
	}
	if _, e := os.Lstat(p.Final); os.IsNotExist(e) || (e == nil && p.Staged != p.Final && a.overwriteApplies(j, p.Final) && verifyPublished(ctx, p.Final, p) != nil) {
		// Either nothing reached the destination yet, or the file still there is the old
		// one the user chose to overwrite and the publish was interrupted before replacing
		// it. The verified stage is installed now; the old file is moved aside only at
		// that moment and removed only after the commit.
		if e = verifyPublished(ctx, p.Staged, p); e != nil {
			return false, e
		}
		dateHandle, e := a.prepareJobDateStage(ctx, j, p.Staged, p)
		if e != nil {
			return false, e
		}
		if dateHandle != nil {
			defer dateHandle.Close()
		}
		backup := ""
		a.mu.Lock()
		if e = ctx.Err(); e == nil && (j.Status == "paused" || j.Status == "canceled") {
			e = context.Canceled
		}
		if e == nil && a.overwriteApplies(j, p.Final) {
			backup, e = moveAsideForOverwrite(p.Final)
		}
		if e == nil {
			if e = ctx.Err(); e == nil {
				e = installDateStage(dateHandle, p.Staged, p.Final)
			}
		}
		if e != nil {
			restoreMovedAside(backup, p.Final)
			backup = ""
		}
		if e == nil {
			e = a.commitPublished(ctx, j, p)
		}
		a.mu.Unlock()
		if e != nil {
			return false, e
		}
		if backup != "" {
			os.Remove(backup)
		}
		if dateHandle != nil {
			dateHandle.Close()
		}
		a.cleanupPublished(j, p)
		return true, nil
	} else if e != nil {
		return false, e
	}
	if e := verifyPublished(ctx, p.Final, p); e != nil {
		return false, e
	}
	a.mu.Lock()
	e := a.commitPublished(ctx, j, p)
	a.mu.Unlock()
	if e != nil {
		return false, e
	}
	a.cleanupPublished(j, p)
	return true, nil
}
func (a *App) cleanupPublished(j *Job, p *FilePublishReceipt) {
	// Receipt stays durable until the next save. Cleanup is idempotent and only
	// removes Sail's staging/source after final bytes have been verified.
	if p.Source != p.Final {
		os.Remove(p.Source)
	}
	if p.Staged != p.Final {
		os.Remove(p.Staged)
	}
	a.mu.Lock()
	if j.PublishReceipt == p {
		j.PublishReceipt = nil
	}
	a.mu.Unlock()
}
func (a *App) publishFile(ctx context.Context, j *Job, source, final string, afterCommit ...func(*FilePublishReceipt)) error {
	if ok, e := a.recoverPublished(ctx, j); ok || e != nil {
		return e
	}
	if e := a.beginFinalizing(ctx, j); e != nil {
		return e
	}
	if e := os.MkdirAll(filepath.Dir(final), 0700); e != nil {
		return e
	}
	overwrite := a.overwriteApplies(j, final)
	if info, e := os.Lstat(final); e == nil {
		if !overwrite || !info.Mode().IsRegular() {
			return errors.New("Destination already exists. Existing files and temporary data were kept")
		}
		// The user chose Overwrite for this file. It stays in place until the install
		// below; only then is it moved aside and, after the commit, removed.
	} else if !os.IsNotExist(e) {
		return e
	}
	sum, n, e := fileDigest(ctx, source)
	if e != nil {
		return e
	}
	staged := filepath.Join(filepath.Dir(final), ".sail-"+j.ID+".publishing")
	// Do not truncate a prior stage: it may be the only copy left after an
	// interrupted cleanup. Validate/reuse it or stop and keep both copies.
	if _, e = os.Lstat(staged); e == nil {
		p := &FilePublishReceipt{Size: n, SHA256: sum}
		if e = verifyPublished(ctx, staged, p); e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The current source is retained. Preserve a stale/partial stage in a
			// newly created directory, never overwrite or delete an unknown stage.
			quarantine, qe := os.MkdirTemp(filepath.Dir(staged), ".sail-"+j.ID+"-preserved-")
			if qe != nil {
				return qe
			}
			if qe = os.Rename(staged, filepath.Join(quarantine, "publishing-data")); qe != nil {
				os.Remove(quarantine)
				return qe
			}
			return a.publishFile(ctx, j, source, final, afterCommit...)
		}
	} else if os.IsNotExist(e) {
		linkErr := errors.New("Use a separate stage for captured server dates")
		if !j.PreserveServerDate {
			linkErr = os.Link(source, staged)
		}
		if linkErr != nil {
			in, er := os.Open(source)
			if er != nil {
				return er
			}
			out, er := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if er != nil {
				in.Close()
				return er
			}
			_, er = io.Copy(out, &contextFileReader{ctx: ctx, r: in})
			in.Close()
			if er == nil {
				er = out.Sync()
			}
			ce := out.Close()
			if er == nil {
				er = ce
			}
			if er != nil {
				os.Remove(staged)
				return er
			}
		}
	} else {
		return e
	}
	p := &FilePublishReceipt{Source: source, Staged: staged, Final: final, SHA256: sum, Size: n}
	if e = verifyPublished(ctx, staged, p); e != nil {
		return e
	}
	dateHandle, e := a.prepareJobDateStage(ctx, j, staged, p)
	if e != nil {
		return e
	}
	if dateHandle != nil {
		defer dateHandle.Close()
	}
	a.mu.Lock()
	if e = ctx.Err(); e == nil && (j.Status == "paused" || j.Status == "canceled") {
		e = context.Canceled
	}
	if e != nil {
		a.mu.Unlock()
		return e
	}
	if e = ctx.Err(); e != nil {
		a.mu.Unlock()
		return e
	}
	old := j.PublishReceipt
	j.PublishReceipt = p
	if e = a.save(); e != nil {
		j.PublishReceipt = old
		a.mu.Unlock()
		return e
	}
	backup := ""
	if overwrite {
		if backup, e = moveAsideForOverwrite(final); e != nil {
			a.mu.Unlock()
			return e
		}
	}
	if e = installDateStage(dateHandle, staged, final); e != nil {
		restoreMovedAside(backup, final)
		a.mu.Unlock()
		return fmt.Errorf("Could not publish without overwriting. Existing files and temporary data were kept: %w", e)
	}
	e = a.commitPublished(ctx, j, p)
	a.mu.Unlock()
	if e != nil {
		// The new file is installed but the completed state could not be saved; the
		// moved-aside old file stays next to it for recovery instead of being deleted.
		return e
	}
	if backup != "" {
		os.Remove(backup)
	}
	if dateHandle != nil {
		dateHandle.Close()
	}
	for _, callback := range afterCommit {
		callback(p)
	}
	a.cleanupPublished(j, p)
	return nil
}

// Only future jobs capture this value. Existing jobs retain their own path.
func (a *App) saveTemporaryFolder(folder string) error {
	folder = strings.TrimSpace(folder)
	if folder != "" && !filepath.IsAbs(folder) {
		return errors.New("Choose an absolute temporary folder or leave it empty")
	}
	if a.folderInsideCredentials(folder) {
		return errors.New("Choose a folder outside Sail's private saved-logins folder")
	}
	old := a.state.TemporaryFolder
	a.state.TemporaryFolder = folder
	if e := a.save(); e != nil {
		a.state.TemporaryFolder = old
		return e
	}
	return nil
}
