package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Explicit discard of retained imported partial files. Only possible while the
// durable PortableRetained pointer exists: bytes that were forgotten earlier are
// never rediscovered or claimed from names alone. The review binds exact paths,
// kind, size, modification time and file identity; apply re-verifies all of
// them before the first removal and again before each removal. Irreversible.
// A same-name swap between the last check and the remove call cannot be fully
// excluded by the filesystem API; that residual is disclosed to the user.

type portableDiscardReview struct {
	Token, ID, Member string
	Paths             []portableRetainedPath
	Infos             []os.FileInfo
	Expires           time.Time
}

type portableDiscardView struct {
	Paths []portableRetainedPath
	Token string
}

// portableDiscardEnabled keeps the action unexposed. Verify-then-remove by name
// cannot guarantee that a replacement file is not deleted, and no platform
// binding (handle-based unlink, Windows semantics) has been validated. Only
// tests enable it. Do not enable for users without a reviewed safe binding.
var portableDiscardEnabled = false

var errDiscardUnavailable = errors.New("Discarding retained files is not available. Use the paths shown to delete them yourself")

var errDiscardChanged = errors.New("Plan review expired or changed; review again")

// portableDiscardInspector is a variable so tests can block it off-lock.
var portableDiscardInspector = inspectPortableDiscard

func inspectPortableDiscard(part string) ([]portableRetainedPath, []os.FileInfo, error) {
	paths, e := inspectPortableRetainedPaths(part)
	if e != nil {
		return nil, nil, e
	}
	infos := make([]os.FileInfo, len(paths))
	regular := 0
	for i, p := range paths {
		switch p.Kind {
		case "absent":
		case "regular":
			st, e := os.Lstat(p.Path)
			if e != nil || !st.Mode().IsRegular() || st.Size() != p.Size {
				return nil, nil, errDiscardChanged
			}
			infos[i] = st
			regular++
		default:
			return nil, nil, errors.New("Retained path is a link or not a regular file; discard refused, review manually")
		}
	}
	if regular == 0 {
		return nil, nil, errors.New("No retained files remain; use forget references instead")
	}
	return paths, infos, nil
}

// Caller holds App.mu and holds it on return.
func (a *App) reviewPortableDiscard(id string) (*portableDiscardView, error) {
	a.portableDiscardReview = portableDiscardReview{}
	if !portableDiscardEnabled {
		return nil, errDiscardUnavailable
	}
	find := func() *Job { return a.findPortableRetainedMember(id) }
	j := find()
	if j == nil {
		return nil, errDiscardChanged
	}
	snap := settingsToken(j)
	_, part := a.paths(j)
	var paths []portableRetainedPath
	var infos []os.FileInfo
	e := a.withoutLock(func() error {
		var err error
		paths, infos, err = portableDiscardInspector(part)
		return err
	})
	if e != nil {
		return nil, e
	}
	j = find()
	if j == nil || settingsToken(j) != snap {
		return nil, errDiscardChanged
	}
	token := randomID(24)
	a.portableDiscardReview = portableDiscardReview{token, id, snap, paths, infos, time.Now().Add(10 * time.Minute)}
	return &portableDiscardView{paths, token}, nil
}

func portableDiscardMatches(root *os.Root, p portableRetainedPath, old os.FileInfo) error {
	st, e := root.Lstat(filepath.Base(p.Path))
	if p.Kind == "absent" {
		if os.IsNotExist(e) {
			return nil
		}
		return errDiscardChanged
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() != p.Size || !st.ModTime().Equal(old.ModTime()) || !os.SameFile(st, old) {
		return errDiscardChanged
	}
	return nil
}

// Caller holds App.mu and holds it on return. Returns the removed paths.
func (a *App) applyPortableDiscard(id, token string) ([]string, error) {
	if !portableDiscardEnabled {
		return nil, errDiscardUnavailable
	}
	r := a.portableDiscardReview
	if token == "" || r.Token != token || r.ID != id {
		return nil, errDiscardChanged
	}
	a.portableDiscardReview = portableDiscardReview{}
	j := a.findPortableRetainedMember(id)
	if j == nil || time.Now().After(r.Expires) || settingsToken(j) != r.Member || len(r.Paths) == 0 {
		return nil, errDiscardChanged
	}
	var removed []string
	e := a.withoutLock(func() error {
		dir := filepath.Dir(r.Paths[0].Path)
		if validateDynamicPlainPath(dir) != nil {
			return errors.New("Retained folder needs manual review; discard refused")
		}
		for _, p := range r.Paths {
			if filepath.Dir(p.Path) != dir {
				return errDiscardChanged
			}
		}
		root, e := os.OpenRoot(dir)
		if e != nil {
			return e
		}
		defer root.Close()
		for i, p := range r.Paths {
			if e := portableDiscardMatches(root, p, r.Infos[i]); e != nil {
				return e
			}
		}
		// Any segment that appeared after review is unreviewed: refuse, so no
		// retained bytes are orphaned by clearing the pointer.
		d, e := root.Open(".")
		if e != nil {
			return e
		}
		names, e := d.ReadDir(-1)
		d.Close()
		if e != nil {
			return e
		}
		reviewed := map[string]bool{}
		for _, p := range r.Paths {
			reviewed[filepath.Base(p.Path)] = true
		}
		prefix := filepath.Base(r.Paths[0].Path) + ".segment-"
		for _, n := range names {
			if strings.HasPrefix(n.Name(), prefix) && !reviewed[n.Name()] {
				return errDiscardChanged
			}
		}
		for i, p := range r.Paths {
			if p.Kind != "regular" {
				continue
			}
			if e := portableDiscardMatches(root, p, r.Infos[i]); e != nil {
				return e
			}
			if e := root.Remove(filepath.Base(p.Path)); e != nil {
				return e
			}
			removed = append(removed, p.Path)
		}
		return nil
	})
	if e != nil {
		if len(removed) > 0 {
			return removed, errors.New("Some retained files were already deleted before an error and cannot be restored. Review the remaining paths again")
		}
		return removed, e
	}
	j = a.findPortableRetainedMember(id)
	if j == nil {
		return removed, errors.New("Retained files were deleted and cannot be restored, but the entry changed. Review the list")
	}
	j.PortableRetained = false
	if e = a.save(); e != nil {
		j.PortableRetained = true
		return removed, errors.New("Retained files were deleted and cannot be restored, but the record could not be saved. Review again to clear it")
	}
	return removed, nil
}
