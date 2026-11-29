//go:build apply_parked

// PARKED: unsafe apply/rollback helper. Excluded from every normal build and test run.
// The audit regressions in zz_audit_v2_apply_test.go document known defects (stage swap after hash,
// unauthenticated record, symlink tmp, orphans, no downgrade authority, no directory fsync).
// Do not wire until a signed-provenance, owned-install, file-identity design exists.

package main

// Update apply and rollback: SOURCE PREPARATION ONLY. Not called from anywhere, not enabled
// (the production publisher key list is empty, so no real update can reach it) and NOT validated
// on Windows. The tests use a temporary directory on Linux. They show the logic order and the
// recovery decisions; they do NOT show Windows rename-of-a-running-program behavior, crash
// durability, antivirus interaction, or elevation. Every one of those is open native work.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type updateRecord struct {
	ID         string `json:"id"` // 16 hex chars, names every owned file
	State      string `json:"state"`
	InstallDir string `json:"installDir"`
	OldSHA     string `json:"oldSha256"`
	NewSHA     string `json:"newSha256"`
	NewSize    int64  `json:"newSize"`
	Version    string `json:"version"`
	Edition    string `json:"edition"`
	Arch       string `json:"arch"`
}

const updateExeName = "Sail.exe"

var updateIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (r *updateRecord) staged() string {
	return filepath.Join(r.InstallDir, updateExeName+".new-"+r.ID)
}
func (r *updateRecord) backup() string {
	return filepath.Join(r.InstallDir, updateExeName+".bak-"+r.ID)
}
func (r *updateRecord) failed() string { return filepath.Join(r.InstallDir, updateExeName+".rb-"+r.ID) }
func (r *updateRecord) live() string   { return filepath.Join(r.InstallDir, updateExeName) }

// Every path comes from the record, so the record is validated before any use: owned names only,
// one directory, a clean absolute install dir.
func (r *updateRecord) validate() error {
	if !updateIDPattern.MatchString(r.ID) || len(r.OldSHA) != 64 || len(r.NewSHA) != 64 || r.NewSize <= 0 {
		return errors.New("Update record is not valid")
	}
	if !filepath.IsAbs(r.InstallDir) || filepath.Clean(r.InstallDir) != r.InstallDir || strings.ContainsRune(r.InstallDir, 0) {
		return errors.New("Update record is not valid")
	}
	if _, e := hex.DecodeString(r.OldSHA); e != nil {
		return errors.New("Update record is not valid")
	}
	if _, e := hex.DecodeString(r.NewSHA); e != nil {
		return errors.New("Update record is not valid")
	}
	return nil
}

// applyFS is the whole filesystem surface, so tests can stop the process at any mutating step.
type applyFS interface {
	Lstat(p string) (os.FileInfo, error)
	Rename(from, to string) error
	Remove(p string) error
	HashFile(p string) (sum string, size int64, head []byte, err error)
	CreateExclusive(p string, r io.Reader) (sum string, n int64, err error)
	WriteDurable(p string, b []byte) error
}

type osApplyFS struct{}

func (osApplyFS) Lstat(p string) (os.FileInfo, error) { return os.Lstat(p) }
func (osApplyFS) Rename(a, b string) error            { return os.Rename(a, b) }
func (osApplyFS) Remove(p string) error               { return os.Remove(p) }
func (osApplyFS) HashFile(p string) (string, int64, []byte, error) {
	fi, e := os.Lstat(p)
	if e != nil {
		return "", 0, nil, e
	}
	if !fi.Mode().IsRegular() {
		return "", 0, nil, errors.New("not a regular file")
	}
	f, e := os.Open(p)
	if e != nil {
		return "", 0, nil, e
	}
	defer f.Close()
	h := sha256.New()
	head := make([]byte, 4096)
	hn, _ := io.ReadFull(f, head)
	head = head[:hn]
	h.Write(head)
	n, e := io.Copy(h, io.LimitReader(f, updateMaxProgram+1))
	if e != nil {
		return "", 0, nil, e
	}
	return hex.EncodeToString(h.Sum(nil)), n + int64(hn), head, nil
}
func (osApplyFS) CreateExclusive(p string, r io.Reader) (string, int64, error) {
	f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if e != nil {
		return "", 0, e
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, updateMaxProgram+1))
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		os.Remove(p) // our own just-created file
		return "", 0, e
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// WriteDurable replaces the record file: write a sibling temp file, flush, rename over, flush
// the directory. Directory flush on Windows is unverified.
func (osApplyFS) WriteDurable(p string, b []byte) error {
	tmp := p + ".tmp"
	f, e := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e := os.Rename(tmp, p); e != nil {
		return e
	}
	if d, e := os.Open(filepath.Dir(p)); e == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

func newUpdateID() (string, error) {
	b := make([]byte, 8)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}

func saveUpdateRecord(fs applyFS, recPath string, r *updateRecord, state string) error {
	r.State = state
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return fs.WriteDurable(recPath, b)
}

// stageVerifiedUpdate verifies the ZIP (publisher signature required), then streams Sail.exe out of
// the ZIP into a new exclusive file next to the installed program while hashing the bytes it
// writes. The ZIP is read again here, so a ZIP swapped after verification fails the hash check.
// It never overwrites: an existing path of that name is an error.
func stageVerifiedUpdate(fs applyFS, recPath, zipPath, installDir, haveVersion, edition, arch string, keys []ed25519PublicKey) (*updateRecord, error) {
	mf, e := verifyUpdateCore(zipPath, haveVersion, edition, arch, keys)
	if e != nil {
		return nil, e
	}
	live := filepath.Join(installDir, updateExeName)
	oldSum, _, _, e := fs.HashFile(live)
	if e != nil {
		return nil, errors.New("The installed program could not be read")
	}
	id, e := newUpdateID()
	if e != nil {
		return nil, e
	}
	r := &updateRecord{ID: id, InstallDir: installDir, OldSHA: oldSum, NewSHA: strings.ToLower(mf.Files[0].SHA256), NewSize: mf.Files[0].Size,
		Version: mf.Version, Edition: mf.Edition, Arch: mf.Arch}
	if e := r.validate(); e != nil {
		return nil, e
	}
	src, e := openZipProgram(zipPath)
	if e != nil {
		return nil, e
	}
	defer src.Close()
	sum, n, e := fs.CreateExclusive(r.staged(), src)
	if e != nil {
		return nil, errors.New("The update could not be staged")
	}
	if sum != r.NewSHA || n != r.NewSize {
		fs.Remove(r.staged())
		return nil, errors.New("The update changed after it was verified")
	}
	if e := saveUpdateRecord(fs, recPath, r, "staged"); e != nil {
		fs.Remove(r.staged())
		return nil, e
	}
	return r, nil
}

// applyUpdate performs the swap. Preconditions are re-checked here, immediately before use.
func applyUpdate(fs applyFS, recPath string, r *updateRecord, runningEdition, runningArch string) error {
	if e := r.validate(); e != nil {
		return e
	}
	if r.Edition != runningEdition || r.Arch != runningArch {
		return errors.New("This update is for a different edition or architecture")
	}
	sum, _, _, e := fs.HashFile(r.live())
	if e != nil || sum != r.OldSHA {
		return errors.New("The installed program changed since the update was staged")
	}
	if _, e := fs.Lstat(r.backup()); e == nil {
		return errors.New("A backup with this name already exists; nothing was changed")
	}
	nsum, nsize, head, e := fs.HashFile(r.staged())
	if e != nil || nsum != r.NewSHA || nsize != r.NewSize || !looksLikeWindowsProgram(head, r.Arch, nsize) {
		return errors.New("The staged update does not match what was verified; nothing was changed")
	}
	if e := saveUpdateRecord(fs, recPath, r, "prepared"); e != nil {
		return e
	}
	if e := fs.Rename(r.live(), r.backup()); e != nil {
		return errors.New("The installed program could not be set aside; nothing was changed")
	}
	if e := fs.Rename(r.staged(), r.live()); e != nil {
		recoverUpdate(fs, recPath, r)
		return errors.New("The update could not be put in place; the previous version was restored")
	}
	if e := saveUpdateRecord(fs, recPath, r, "installed"); e != nil {
		return e
	}
	if s, _, _, e := fs.HashFile(r.live()); e != nil || s != r.NewSHA {
		_ = rollbackUpdate(fs, recPath, r)
		return errors.New("The installed update did not verify; the previous version was restored")
	}
	return nil
}

// recoverUpdate decides from what is actually on disk, not from the saved state alone (the state
// can lag by one step after a stop). It only ever touches the record's own paths. It either
// leaves the old program in place or the new one, never neither, and refuses an unknown file.
func recoverUpdate(fs applyFS, recPath string, r *updateRecord) (string, error) {
	if e := r.validate(); e != nil {
		return "", e
	}
	liveSum, _, _, le := fs.HashFile(r.live())
	switch {
	case le == nil && liveSum == r.NewSHA:
		fs.Remove(r.staged())
		return "new", saveUpdateRecord(fs, recPath, r, "installed")
	case le == nil && liveSum == r.OldSHA:
		if _, e := fs.Lstat(r.staged()); e == nil {
			fs.Remove(r.staged())
		}
		return "old", saveUpdateRecord(fs, recPath, r, "aborted")
	case le == nil:
		return "", errors.New("The installed program is not recognized; nothing was changed")
	}
	if _, e := fs.Lstat(r.live()); e == nil {
		return "", errors.New("The installed program cannot be read; nothing was changed")
	}
	if bs, _, _, e := fs.HashFile(r.backup()); e == nil && bs == r.OldSHA {
		if e := fs.Rename(r.backup(), r.live()); e != nil {
			return "", e
		}
		fs.Remove(r.staged())
		return "old", saveUpdateRecord(fs, recPath, r, "aborted")
	}
	return "", errors.New("The previous version could not be found; manual repair is needed")
}

// rollbackUpdate returns to the saved previous version after an update was installed. The current
// program must be exactly the one this record installed, the backup exactly the old one.
func rollbackUpdate(fs applyFS, recPath string, r *updateRecord) error {
	if e := r.validate(); e != nil {
		return e
	}
	if s, _, _, e := fs.HashFile(r.live()); e != nil || s != r.NewSHA {
		return errors.New("The installed program is not the update recorded here; nothing was changed")
	}
	if s, _, _, e := fs.HashFile(r.backup()); e != nil || s != r.OldSHA {
		return errors.New("The saved previous version is missing or changed; nothing was changed")
	}
	if _, e := fs.Lstat(r.failed()); e == nil {
		return errors.New("A file with the rollback name already exists; nothing was changed")
	}
	if e := fs.Rename(r.live(), r.failed()); e != nil {
		return errors.New("The update could not be set aside; nothing was changed")
	}
	if e := fs.Rename(r.backup(), r.live()); e != nil {
		fs.Rename(r.failed(), r.live())
		return errors.New("The previous version could not be restored; the update was kept")
	}
	if s, _, _, e := fs.HashFile(r.live()); e != nil || s != r.OldSHA {
		return errors.New("The restored program did not verify")
	}
	return saveUpdateRecord(fs, recPath, r, "rolled-back")
}
