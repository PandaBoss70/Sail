package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// linkStage is the handle-bound non-replacing publish step; a variable only so a test can force the cross-device branch.
var linkStage = linkStageNoReplace

// ordinaryHandlePublish switches ordinary single-stream downloads (no captured server date) to a publish that works on the
// retained, readable handle of the finished part file. It is OFF: the Windows rename primitive behind it has never run natively.
// The path-based publishFile stays the live behavior until audit and native evidence.
var ordinaryHandlePublish = false

// publishOrdinaryHandle publishes the file behind f as final. The receipt names only final (Source=Staged=Final), so a crash
// replay verifies final by hash and never removes anything by name. Nothing is removed by path here either.
// Across directories on different volumes the bytes are copied from the same handle into a stage this call creates
// exclusively, and that stage handle is then linked or renamed without replacing.
func (a *App) publishOrdinaryHandle(ctx context.Context, j *Job, f *os.File, final string, afterCommit ...func(*FilePublishReceipt)) error {
	return a.publishOrdinaryHandleBound(ctx, j, f, final, "", afterCommit...)
}

// publishOrdinaryHandleBound is publishOrdinaryHandle that also refuses when the bytes behind f hash to anything other
// than expect (when expect is not empty): the receipt can only ever name bytes the caller already verified.
func (a *App) publishOrdinaryHandleBound(ctx context.Context, j *Job, f *os.File, final, expect string, afterCommit ...func(*FilePublishReceipt)) error {
	if done, e := a.settleIntentReceipt(ctx, j, final); done || e != nil {
		return e
	}
	a.mu.Lock()
	intent := j.PublishReceipt != nil && j.PublishReceipt.Intent
	a.mu.Unlock()
	if !intent { // an intent record without a final is not a recoverable publish; this call proves its own bytes below
		if ok, e := a.recoverPublished(ctx, j); ok || e != nil {
			return e
		}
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
			return fmt.Errorf("Destination already exists. The finished download was kept at %s", f.Name())
		}
		// The old file stays until the link below; only then is it moved aside.
	} else if !os.IsNotExist(e) {
		return e
	}
	sum, n, e := handleDigest(ctx, f)
	if e != nil {
		return e
	}
	if j.Total >= 0 && n != j.Total {
		return io.ErrUnexpectedEOF
	}
	if expect != "" && sum != expect {
		return errors.New("The finished file changed after it was checked. Nothing was published.")
	}
	// The server date is applied through the retained handle (not by name) before the file gets its final name.
	a.mu.Lock()
	dateOn, rawDate := j.PreserveServerDate && !j.IsVideo, j.ServerDate
	a.mu.Unlock()
	if dateOn {
		warning := ""
		if when, ok := parseServerDate(rawDate); !ok {
			warning = "Server date could not be applied; file contents were kept"
		} else if e := setOpenFileServerDate(f, when); e != nil {
			warning = "Server date could not be applied; file contents were kept"
		}
		a.mu.Lock()
		j.ServerDateWarning = warning
		a.mu.Unlock()
	}
	p := &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n, Intent: true, DateRequested: dateOn}
	a.mu.Lock()
	if e = ctx.Err(); e == nil && (j.Status == "paused" || j.Status == "canceled") {
		e = context.Canceled
	}
	if e != nil {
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
			j.PublishReceipt = old
			a.save()
			a.mu.Unlock()
			return e
		}
	}
	e = linkStage(f, final)
	if e != nil && isCrossDevice(e) {
		// The long copy and hash run without the global lock; cancel and pause are checked again before the link.
		a.mu.Unlock()
		stage, dateWarn, ce := a.copyStage(ctx, f, final, sum, n, dateOn, rawDate)
		a.mu.Lock()
		e = ce
		if e == nil {
			if e = ctx.Err(); e == nil && (j.Status == "paused" || j.Status == "canceled") {
				e = context.Canceled
			}
			if e == nil {
				if dateWarn {
					j.ServerDateWarning = "Server date could not be applied; file contents were kept"
				}
				e = linkStage(stage, final)
			}
			if e != nil {
				stage.Truncate(0) // never linked: empty the copy through its own handle to give the disk back
			}
			stage.Close()
		}
	}
	if e != nil {
		restoreMovedAside(backup, final)
		j.PublishReceipt = old
		a.save() // best effort: the receipt must not point at a file that was never published
		a.mu.Unlock()
		if errors.Is(e, os.ErrExist) {
			return fmt.Errorf("Destination already exists. The finished download was kept at %s", f.Name())
		}
		return fmt.Errorf("Could not publish without overwriting. The finished download was kept at %s and existing files were not changed: %w", f.Name(), e)
	}
	e = a.commitPublished(ctx, j, p)
	a.mu.Unlock()
	if e != nil {
		return e // final is published; the receipt stays for crash replay by hash, and the moved-aside old file stays for recovery
	}
	if backup != "" {
		os.Remove(backup)
	}
	for _, cb := range afterCommit {
		cb(p)
	}
	a.mu.Lock()
	if j.PublishReceipt == p {
		j.PublishReceipt = nil
	}
	a.mu.Unlock()
	return nil
}

func handleDigest(ctx context.Context, f *os.File) (string, int64, error) {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return "", 0, e
	}
	h := sha256.New()
	n, e := io.Copy(h, &contextFileReader{ctx: ctx, r: f})
	return fmt.Sprintf("%x", h.Sum(nil)), n, e
}

// copyStage copies the retained handle into a stage created exclusively next to final and checks the copy by hash through
// the stage handle. The caller links the returned handle and closes it; the stage name is never removed by path. It does
// not take a.mu. dateWarn tells the caller to set the warning.
func (a *App) copyStage(ctx context.Context, f *os.File, final, sum string, size int64, dateOn bool, rawDate string) (stage *os.File, dateWarn bool, err error) {
	dir, base := filepath.Split(final)
	stage, e := openExclusiveStage(filepath.Clean(dir), ".sail-copy-"+randomHex(8)+"-"+base+".part")
	if e != nil {
		return nil, false, e
	}
	fail := func(e error) (*os.File, bool, error) {
		stage.Truncate(0)
		stage.Close()
		return nil, false, e
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return fail(e)
	}
	var src io.Reader = &contextFileReader{ctx: ctx, r: f}
	if copyReadHook != nil {
		src = &hookReader{r: src, hook: copyReadHook}
	}
	if _, e = io.Copy(stage, src); e != nil {
		return fail(e)
	}
	if e = stage.Sync(); e != nil {
		return fail(e)
	}
	got, n, e := handleDigest(ctx, stage)
	if e != nil || got != sum || n != size {
		if e == nil {
			e = errors.New("copy did not match the downloaded bytes")
		}
		return fail(e)
	}
	if dateOn {
		// The copy is a new file: it does not inherit the date set on the source handle, so apply it to this handle too.
		when, ok := parseServerDate(rawDate)
		if !ok || setOpenFileServerDate(stage, when) != nil {
			dateWarn = true
		}
	}
	return stage, dateWarn, nil
}

// copyThenLink is copyStage followed by the link, for callers that do not hold a.mu.
func (a *App) copyThenLink(ctx context.Context, f *os.File, final, sum string, size int64, dateOn bool, rawDate string) (bool, error) {
	stage, dateWarn, e := a.copyStage(ctx, f, final, sum, size, dateOn, rawDate)
	if e != nil {
		return false, e
	}
	defer stage.Close()
	return dateWarn, linkStage(stage, final)
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// settleIntentReceipt resolves a receipt left by a handle-bound publish that was interrupted. The receipt is only an intent:
// no final yet means nothing was published, so it is cleared and the caller publishes again. A final that exists must match
// the receipt by hash to complete the job; any other bytes are kept as they are and the job fails closed (never treated as absence).
// It reports true when the job was completed.
func (a *App) settleIntentReceipt(ctx context.Context, j *Job, final string) (bool, error) {
	a.mu.Lock()
	r := j.PublishReceipt
	a.mu.Unlock()
	if r == nil || !r.Intent {
		return false, nil
	}
	// The saved state is not an authority for paths: the receipt must name exactly the destination this job computes.
	if r.Final != final || r.Source != final || r.Staged != final {
		return false, errors.New("The saved finish record does not name this download's destination. Nothing was changed")
	}
	if _, e := os.Lstat(r.Final); os.IsNotExist(e) {
		return false, nil // nothing published; the record stays as proof of the finished body until a verified publish replaces it
	} else if e != nil {
		return false, e
	}
	if e := verifyPublished(ctx, r.Final, r); e != nil {
		if a.overwriteApplies(j, r.Final) {
			// The file at the destination is still the old one the user chose to
			// overwrite: the interrupted publish never replaced it. Nothing was
			// published, so the caller publishes again and replaces it at the link.
			return false, nil
		}
		return false, fmt.Errorf("A file at the destination does not match the finished download. Both were kept: %w", e)
	}
	a.mu.Lock()
	if r.DateRequested {
		// The date was applied (or not) through a handle that no longer exists. A hash match never licenses touching a path,
		// so the file stays as it is and the user is told the date was not confirmed.
		j.ServerDateWarning = "Server date was not confirmed after an interrupted finish; file contents were kept"
	}
	e := a.commitPublished(ctx, j, r)
	if e == nil && j.PublishReceipt == r {
		j.PublishReceipt = nil
	}
	a.mu.Unlock()
	return e == nil, e
}

// resumeInterruptedPublish runs before a restarted download asks the server for anything. If an interrupted handle-bound
// publish left an intent receipt, the finished part is published from a fresh handle only when its size and hash equal the
// receipt. Any other state at the part name is never adopted or resumed: the job restarts from zero on a fresh exclusive
// stage (single stream), the old file is kept untouched, and the intent record is dropped only then.
// Returns true when the job was settled here.
func (a *App) resumeInterruptedPublish(ctx context.Context, j *Job, part, final string) (bool, error) {
	if !ordinaryHandlePublish {
		return false, nil
	}
	a.mu.Lock()
	r := j.PublishReceipt
	a.mu.Unlock()
	if r == nil || !r.Intent {
		return false, nil
	}
	if done, e := a.settleIntentReceipt(ctx, j, final); done || e != nil {
		return done, e
	}
	// One open without following links, judged on the handle. A link, a folder or any open failure is "not the finished body".
	if f, e := openExistingPart(part); e == nil {
		sum, n, e := handleDigest(ctx, f)
		if e == nil && sum == r.SHA256 && n == r.Size {
			e = a.publishOrdinaryHandle(ctx, j, f, final)
			f.Close()
			return true, e
		}
		f.Close()
	}
	// Not the finished body (or gone): restart from zero on a fresh exclusive stage. Old bytes stay where they are.
	a.mu.Lock()
	old := *j
	j.PublishReceipt = nil
	j.LoginRetryGuard = true
	j.StageSalt = "-" + randomID(16)
	j.ETag, j.Modified, j.Done, j.Total, j.Segments = "", "", 0, -1, nil
	if e := a.save(); e != nil {
		*j = old
		a.mu.Unlock()
		return true, e
	}
	a.mu.Unlock()
	return false, nil
}

// openExistingPart is openPartForPublish for a file that must already exist: it never creates the name.
func openExistingPart(path string) (*os.File, error) {
	return openPartForPublish(path, os.O_RDWR)
}

// copyReadHook is a test seam: it runs before every read of the unlocked copy with the bytes read so far.
var copyReadHook func(read int64)

type hookReader struct {
	r    io.Reader
	hook func(int64)
	n    int64
}

func (h *hookReader) Read(p []byte) (int, error) {
	h.hook(h.n)
	n, e := h.r.Read(p)
	h.n += int64(n)
	return n, e
}
