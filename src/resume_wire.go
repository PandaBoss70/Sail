package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// resumeExistingEnabled switches on "resume from an earlier partial file". It is OFF. The code path is tested on Linux only;
// the Windows file calls it uses have not run natively. With it off, entries removed from the list record nothing, the
// route below refuses, and the state field stays empty.
var resumeExistingEnabled = false

// EarlierPartial is the proof Sail kept about a partial file it wrote for an entry that was later removed. It is data
// only: the file itself is never opened for writing, moved or deleted by this feature.
type EarlierPartial = PartCheckpoint

const maxEarlierPartials = 50

// recordEarlierPartials is called under mu with the jobs being removed. A job counts only when Sail recorded a full
// proof for its partial (strong ETag, exact URL, size, SHA-256, request binding) and the partial is a regular file.
func (a *App) recordEarlierPartials(removed []*Job) {
	if !resumeExistingEnabled {
		return
	}
	for _, j := range removed {
		cp := j.PartState
		if cp == nil || cp.Name == "" || cp.URL == "" || cp.Size <= 0 || len(cp.SHA256) != 64 || !strongETag(cp.ETag) || cp.Bind == "" {
			continue
		}
		if st, e := os.Lstat(cp.Name); e != nil || !st.Mode().IsRegular() || st.Size() < cp.Size {
			continue
		}
		dup := false
		for _, o := range a.state.EarlierPartials {
			if o.Name == cp.Name {
				dup = true
			}
		}
		if dup {
			continue
		}
		a.state.EarlierPartials = append(a.state.EarlierPartials, *cp)
		if len(a.state.EarlierPartials) > maxEarlierPartials {
			a.state.EarlierPartials = append([]EarlierPartial(nil), a.state.EarlierPartials[len(a.state.EarlierPartials)-maxEarlierPartials:]...)
		}
	}
}

// earlierPartialsFor lists, under mu, the recorded partials for this exact URL: from removed entries and from entries
// still in the list that are not running and are not the target.
func (a *App) earlierPartialsFor(url, excludeID string) []EarlierPartial {
	var out []EarlierPartial
	seen := map[string]bool{}
	add := func(cp *PartCheckpoint) {
		if cp == nil || cp.URL != url || cp.Name == "" || seen[cp.Name] {
			return
		}
		seen[cp.Name] = true
		out = append(out, *cp)
	}
	for i := range a.state.EarlierPartials {
		add(&a.state.EarlierPartials[i])
	}
	for _, j := range a.state.Jobs {
		if j.ID != excludeID && !j.Running && j.Status != "queued" && j.Status != "scheduled" && j.Status != "pending" {
			add(j.PartState)
		}
	}
	return out
}

// adoptEarlierPartial copies the proven prefix of an earlier partial into a fresh exclusive stage for the target job.
// The target must be a waiting job for the same URL with no partial of its own. The copy is hashed while it is written
// and must equal the recorded SHA-256; on any mismatch the stage is emptied through its own handle and nothing changes.
// The download then starts as usual and still asks the server for the remaining bytes with the recorded validator, so
// a changed file is refused by the server check, not trusted.
func (a *App) adoptEarlierPartial(ctx context.Context, id, source string) error {
	if !resumeExistingEnabled {
		return errors.New("Resuming from an earlier file is not available in this build")
	}
	a.mu.Lock()
	var j *Job
	for _, x := range a.state.Jobs {
		if x.ID == id {
			j = x
		}
	}
	if j == nil {
		a.mu.Unlock()
		return errors.New("Download not found")
	}
	if j.Running || j.IsVideo || j.Dynamic != nil || j.PortablePublicOnly || (j.Status != "queued" && j.Status != "pending") || j.PartState != nil || j.Done != 0 {
		a.mu.Unlock()
		return errors.New("This download cannot take an earlier partial file")
	}
	var cp *EarlierPartial
	for _, c := range a.earlierPartialsFor(j.URL, j.ID) {
		if c.Name == source {
			c := c
			cp = &c
		}
	}
	if cp == nil {
		a.mu.Unlock()
		return errors.New("That earlier file is not recorded for this link")
	}
	if _, part := a.paths(j); filepath.Clean(part) == filepath.Clean(cp.Name) {
		a.mu.Unlock()
		return errors.New("That earlier file is already this download's partial")
	}
	oldSalt := j.StageSalt
	j.StageSalt = "-" + randomID(16)
	_, newPart := a.paths(j)
	a.mu.Unlock()
	restore := func() { a.mu.Lock(); j.StageSalt = oldSalt; a.mu.Unlock() }
	if e := os.MkdirAll(filepath.Dir(newPart), 0700); e != nil {
		restore()
		return e
	}
	in, e := openPartForPublish(cp.Name, os.O_RDONLY)
	if e != nil {
		restore()
		return errors.New("The earlier file cannot be opened")
	}
	defer in.Close()
	if st, se := in.Stat(); se != nil || st.Size() < cp.Size {
		restore()
		return errors.New("The earlier file is missing bytes")
	}
	out, e := openExclusiveStage(filepath.Dir(newPart), filepath.Base(newPart))
	if e != nil {
		restore()
		return e
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, h), &contextFileReader{ctx: ctx, r: io.NewSectionReader(in, 0, cp.Size)})
	if e != nil || n != cp.Size || hex.EncodeToString(h.Sum(nil)) != cp.SHA256 || out.Sync() != nil {
		out.Truncate(0) // our own stage, emptied through its handle; the name stays (never removed by name)
		out.Close()
		restore()
		if e != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("The earlier file no longer matches what Sail recorded. Nothing was changed")
	}
	out.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.Running || j.PartState != nil || j.Done != 0 {
		return errors.New("This download changed while the earlier file was being checked. Nothing was changed")
	}
	oldETag, oldMod, oldDone := j.ETag, j.Modified, j.Done
	j.PartState = &PartCheckpoint{Name: newPart, Size: cp.Size, SHA256: cp.SHA256, ETag: cp.ETag, Modified: cp.Modified, URL: cp.URL, Bind: cp.Bind}
	j.ETag, j.Modified, j.Done = cp.ETag, cp.Modified, cp.Size
	if e := a.save(); e != nil {
		j.PartState, j.ETag, j.Modified, j.Done, j.StageSalt = nil, oldETag, oldMod, oldDone, oldSalt
		return e
	}
	return nil
}
