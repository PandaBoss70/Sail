package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"time"
)

// mpv lives in the managed-tools folder next to the other tools, with the same package layout
// (packages/mpv/<sha256>/ with an encrypted receipt). Its selection is kept in its own file, active-mpv.json,
// and NOT in active.json, so the yt-dlp / deno / ffmpeg / N_m3u8DL-RE selection, its exact-set checks and its
// repair never see mpv, and mpv never depends on them.

// mpvRoot is SailData\managed-tools on Windows. Empty means the old loose install in the tools folder.
var mpvRoot string

// macToolsRoot is <data folder>/tools on macOS (mpv goes in its mpv folder; see mpv_darwin.go). It is set when the
// engine opens its data folder, never inside Sail.app; empty (tests, other systems) keeps the older lookup.
var macToolsRoot string

func macMpvActive() bool { return runtime.GOOS == "darwin" && macToolsRoot != "" }

type mpvSelection struct{ ID, Version string }

func mpvSelectionPath(root string) string { return filepath.Join(root, "active-mpv.json") }
func mpvPackageDir(root, id string) string {
	return filepath.Join(root, "packages", "mpv", id)
}

func readMpvSelection(root string) (mpvSelection, error) {
	var s mpvSelection
	if root == "" {
		return s, errors.New("no registry")
	}
	b, e := os.ReadFile(mpvSelectionPath(root))
	if e != nil {
		return s, e
	}
	if len(b) > 4096 || json.Unmarshal(b, &s) != nil || !validManagedPackageID(s.ID) || !stableToolTag("mpv", s.Version) {
		return mpvSelection{}, errors.New("Invalid mpv selection")
	}
	return s, nil
}

func writeMpvSelection(root string, s mpvSelection) error {
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	tmp, e := os.CreateTemp(root, ".active-mpv-")
	if e != nil {
		return e
	}
	_, e = tmp.Write(b)
	if e == nil {
		e = tmp.Sync()
	}
	ce := tmp.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = replaceLicenseFile(tmp.Name(), mpvSelectionPath(root))
	}
	if e != nil {
		os.Remove(tmp.Name())
	}
	return e
}

var mpvValidateExe = validateToolPE

var mpvAllowedFiles = map[string]bool{"receipt.dpapi": true, "mpv.exe": true, "mpv-license.gpl": true, "mpv-copyright.txt": true, "mpv-notice.txt": true}

func validateMpvPackageDir(dir string) error {
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if !mpvAllowedFiles[entry.Name()] || entry.IsDir() {
			return errors.New("Unexpected managed tool file")
		}
		p := filepath.Join(dir, entry.Name())
		if e := rejectToolReparse(p); e != nil {
			return e
		}
		if st, e := os.Lstat(p); e != nil || !st.Mode().IsRegular() {
			return errors.New("Invalid managed tool file")
		}
	}
	for _, n := range []string{"mpv.exe", "mpv-license.gpl"} {
		if st, e := os.Stat(filepath.Join(dir, n)); e != nil || st.Size() == 0 {
			return errors.New("The mpv package is incomplete")
		}
	}
	return mpvValidateExe(filepath.Join(dir, "mpv.exe"))
}

func checkMpvPackagePath(root, id string) error {
	for _, p := range []string{root, filepath.Join(root, "packages"), filepath.Join(root, "packages", "mpv"), mpvPackageDir(root, id)} {
		if e := rejectToolReparse(p); e != nil {
			return e
		}
		if st, e := os.Lstat(p); e != nil || !st.IsDir() {
			return errors.New("Invalid managed tool directory")
		}
	}
	return nil
}

// verifyMpvSelected checks the selected package like the other tools are checked before use.
func verifyMpvSelected(root string) (string, error) {
	s, e := readMpvSelection(root)
	if e != nil {
		return "", e
	}
	if e = checkMpvPackagePath(root, s.ID); e != nil {
		return "", e
	}
	dir := mpvPackageDir(root, s.ID)
	if e = verifyToolPackageReceipt("mpv", s.ID, dir); e != nil {
		return "", e
	}
	if e = validateMpvPackageDir(dir); e != nil {
		return "", e
	}
	return filepath.Join(dir, "mpv.exe"), nil
}

// mpvRegistryInstalled is true when a registry package is selected (not verified; see verifyMpvSelected).
func mpvRegistryInstalled() (mpvSelection, bool) {
	if mpvRoot == "" {
		return mpvSelection{}, false
	}
	s, e := readMpvSelection(mpvRoot)
	if e != nil {
		return mpvSelection{}, false
	}
	return s, true
}

// mpvPlayerDir is where the player's key/script files are written. It sits beside the packages, outside any
// hashed package folder, because those folders are read-only by design.
func mpvPlayerDir() string {
	if _, ok := mpvRegistryInstalled(); ok {
		return filepath.Join(mpvRoot, "mpv-player")
	}
	if macMpvActive() {
		// Not beside the binary: that is inside a checked mpv.app, or Homebrew's bin folder.
		return filepath.Join(macToolsRoot, "mpv", "player")
	}
	return filepath.Join(filepath.Dir(mpvPath()), "player")
}

// mpvCheckBeforeLaunch verifies a registry package before it is started. A legacy loose install is not checked.
func mpvCheckBeforeLaunch() error {
	if _, ok := mpvRegistryInstalled(); !ok && macMpvActive() {
		// macOS: Sail's own copy is checked against its sealed receipt; a Homebrew mpv is the user's own program.
		if !mpvMacIsInstalledCopy(mpvPath()) {
			return nil
		}
		if e := verifyMacMpv(); e != nil {
			sailLogC("TOOLS", "mpv check failed: %v", e)
			return errors.New("The mpv package did not pass its check. Open External tools and install mpv again.")
		}
		return nil
	}
	if _, ok := mpvRegistryInstalled(); !ok {
		return nil
	}
	if _, e := verifyMpvSelected(mpvRoot); e != nil {
		sailLogC("TOOLS", "mpv package check failed: %v", e)
		return errors.New("The mpv package did not pass its check. Open External tools and install mpv again.")
	}
	return nil
}

func installMpvToRegistry(ctx context.Context, root string, rel ToolRelease, commit string) error {
	return installMpvToRegistryWith(ctx, root, rel, func(ctx context.Context, archive, p string) error {
		return prepareMpvPackage(ctx, rel, commit, archive, p)
	})
}

var mpvStageRe = regexp.MustCompile(`^\.stage-`)

func installMpvToRegistryWith(ctx context.Context, root string, rel ToolRelease, prepare func(ctx context.Context, archive, p string) error) error {
	if !validManagedPackageID(rel.SHA256) || !stableToolTag("mpv", rel.Version) || !trustedToolAssetURL(rel.URL, toolProviders["mpv"]) {
		return errors.New("Invalid external tool release")
	}
	parent := filepath.Join(root, "packages", "mpv")
	for _, p := range []string{root, filepath.Join(root, "packages"), parent} {
		if _, e := os.Lstat(p); e == nil {
			if e = rejectToolReparse(p); e != nil {
				return e
			}
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	if e := os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	for _, p := range []string{root, filepath.Join(root, "packages"), parent} {
		if e := rejectToolReparse(p); e != nil {
			return e
		}
	}
	entries, e := os.ReadDir(parent)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if mpvStageRe.MatchString(entry.Name()) && entry.IsDir() {
			if e = os.RemoveAll(filepath.Join(parent, entry.Name())); e != nil {
				return e
			}
		}
	}
	dest := mpvPackageDir(root, rel.SHA256)
	if _, e := os.Lstat(dest); e == nil {
		if checkMpvPackagePath(root, rel.SHA256) == nil && verifyToolPackageReceipt("mpv", rel.SHA256, dest) == nil && validateMpvPackageDir(dest) == nil {
			return writeMpvSelection(root, mpvSelection{rel.SHA256, rel.Version})
		}
		aside := filepath.Join(parent, ".damaged-"+strconv.FormatInt(time.Now().UnixNano(), 10))
		if e = os.Rename(dest, aside); e != nil {
			return errors.New("A damaged tool folder could not be replaced. Close other programs that use it and try again")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if rel.Size <= 0 || rel.Size > 200<<20 {
		return errors.New("Invalid external tool package size")
	}
	if e := ensureToolDiskSpace(parent, uint64(rel.Size)+(400<<20)+(64<<20)); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(parent, ".stage-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	p := filepath.Join(stage, "package")
	if e = os.Mkdir(p, 0700); e != nil {
		return e
	}
	if e = prepare(ctx, filepath.Join(stage, "archive"), p); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = verifyToolPackageReceipt("mpv", rel.SHA256, p); e != nil {
		return e
	}
	if e = validateMpvPackageDir(p); e != nil {
		return e
	}
	if e = rejectToolReparse(parent); e != nil {
		return e
	}
	if _, e = os.Lstat(dest); !os.IsNotExist(e) {
		return errors.New("Managed tool destination already exists")
	}
	if e = os.Rename(p, dest); e != nil {
		return e
	}
	return writeMpvSelection(root, mpvSelection{rel.SHA256, rel.Version})
}

func prepareMpvPackage(ctx context.Context, rel ToolRelease, commit, archive, p string) error {
	if e := downloadToolAsset(ctx, "mpv", rel, archive); e != nil {
		return e
	}
	defer os.Remove(archive)
	f, e := os.Open(archive)
	if e != nil {
		return e
	}
	h := sha256.New()
	_, e = io.Copy(h, toolContextReader{ctx, f})
	f.Close()
	if e != nil {
		return e
	}
	if hex.EncodeToString(h.Sum(nil)) != rel.SHA256 {
		return errors.New("The mpv download did not match its checksum and was discarded")
	}
	if e = extractMpv7z(ctx, archive, filepath.Join(p, "mpv.exe")); e != nil {
		return e
	}
	if e = mpvValidateExe(filepath.Join(p, "mpv.exe")); e != nil {
		return e
	}
	gpl, e := fetchMpvLicenseFile(ctx, commit, "LICENSE.GPL")
	if e != nil {
		return e
	}
	cp, e := fetchMpvLicenseFile(ctx, commit, "Copyright")
	if e != nil {
		return e
	}
	return finishMpvPackage(rel, commit, p, gpl, cp)
}

func finishMpvPackage(rel ToolRelease, commit, p string, gpl, cp []byte) error {
	for name, b := range map[string][]byte{"mpv-license.gpl": gpl, "mpv-copyright.txt": cp, "mpv-notice.txt": []byte(mpvLicenseNotice(rel, commit))} {
		if e := os.WriteFile(filepath.Join(p, name), b, 0600); e != nil {
			return e
		}
	}
	return writeToolPackageReceipt("mpv", rel, p)
}
