package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"syscall"
	"time"
)

// HTTP Last-Modified is a server claim, not proof of a resource's birth date.
// The upper bound also keeps Unix nanosecond conversion in its supported range.
func parseServerDate(raw string) (time.Time, bool) {
	v, e := http.ParseTime(raw)
	if e != nil || v.Year() < 1970 || v.Year() > 2200 {
		return time.Time{}, false
	}
	return v.UTC(), true
}

// Used only on Sail's verified pre-publication stage, never by path on an
// arbitrary completed file. The open handle is identity-checked before writing
// dates. Symlinks and replacement files are refused. This helper does not publish.
func setVerifiedStageServerDate(ctx context.Context, path, raw string, p *FilePublishReceipt) error {
	when, ok := parseServerDate(raw)
	if !ok {
		return errors.New("Server date is missing or invalid; file dates were not changed")
	}
	f, e := openVerifiedServerDateStage(ctx, path, p)
	if e != nil {
		return e
	}
	defer f.Close()
	return setOpenFileServerDate(f, when)
}
func openVerifiedServerDateStage(ctx context.Context, path string, receipt *FilePublishReceipt) (*os.File, error) {
	if receipt == nil {
		return nil, errors.New("Server date requires a verified publishing stage")
	}
	before, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("Server date requires a regular publishing stage")
	}
	f, e := openServerDateStage(path)
	if e != nil {
		return nil, e
	}
	bad := func(e error) (*os.File, error) { f.Close(); return nil, e }
	st, e := f.Stat()
	if e != nil {
		return bad(e)
	}
	if !st.Mode().IsRegular() || !os.SameFile(before, st) || st.Size() != receipt.Size {
		return bad(errors.New("Publishing stage changed before applying server date"))
	}
	sum, n, e := stageHandleDigest(ctx, f)
	if e != nil {
		return bad(e)
	}
	if n != receipt.Size || sum != receipt.SHA256 {
		return bad(errors.New("Publishing stage differs from the saved publish receipt"))
	}
	if e = ctx.Err(); e != nil {
		return bad(e)
	}
	return f, nil
}

// Expensive file verification runs outside App.mu. Keep its handle open through
// install so the chosen inode, rather than a later pathname lookup, is linked.
func (a *App) prepareJobDateStage(ctx context.Context, j *Job, path string, p *FilePublishReceipt) (*os.File, error) {
	a.mu.Lock()
	enabled, raw := j.PreserveServerDate && !j.IsVideo, j.ServerDate
	a.mu.Unlock()
	if !enabled {
		return nil, nil
	}
	f, e := openVerifiedServerDateStage(ctx, path, p)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Publishing stage could not be safely verified; temporary data was kept")
	}
	warning := ""
	when, ok := parseServerDate(raw)
	if !ok {
		warning = "Server date could not be applied; file contents were kept"
	} else if e = setOpenFileServerDate(f, when); e != nil {
		warning = "Server date could not be applied; file contents were kept"
	}
	a.mu.Lock()
	j.ServerDateWarning = warning
	a.mu.Unlock()
	if e = ctx.Err(); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
func installDateStage(f *os.File, stage, final string) error {
	if f != nil {
		if e := linkOpenServerDateStage(f, stage, final); e != nil {
			if os.IsExist(e) {
				return errors.New("Destination already exists. Existing files and temporary data were kept")
			}
			if errors.Is(e, syscall.ENOSYS) || errors.Is(e, syscall.EOPNOTSUPP) || errors.Is(e, syscall.EXDEV) {
				return errors.New("Server-date publication needs a supported link-capable filesystem; temporary data was kept")
			}
			return errors.New("Server-date publication failed; existing files and temporary data were kept")
		}
		return nil
	}
	return linkPathNoReplace(stage, final)
}

func stageHandleDigest(ctx context.Context, f *os.File) (string, int64, error) {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return "", 0, e
	}
	h := sha256.New()
	n, e := io.Copy(h, &contextFileReader{ctx: ctx, r: f})
	return hex.EncodeToString(h.Sum(nil)), n, e
}

// Called with App.mu held. Only accepted metadata controls dates. This is
// separate from Modified, which remains an existing resume validator.
func captureJobServerDate(j *Job, raw string) {
	if !j.PreserveServerDate {
		return
	}
	j.ServerDate = ""
	if v, ok := parseServerDate(raw); ok {
		j.ServerDate = v.Format(http.TimeFormat)
	}
}
func (a *App) savePreserveServerDate(enabled bool) error {
	old := a.state.PreserveServerDate
	a.state.PreserveServerDate = enabled
	if e := a.save(); e != nil {
		a.state.PreserveServerDate = old
		return e
	}
	return nil
}
