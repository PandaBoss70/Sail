//go:build darwin

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// mpv on macOS. Sail installs the official build from the mpv-player/mpv GitHub release (mpv-v<ver>-macos-15-arm.zip
// or ...-intel.zip, chosen by the real CPU so a Rosetta run still gets the arm build). The zip is checked against the
// size and SHA-256 GitHub records, then read with Go: the official zip holds one mpv.tar.gz, which Go unpacks with
// strict path checks (no other tool touches the archive). The result must contain only mpv.app (plus licence files), no symlink may point out of the
// app, and `codesign --verify --deep --strict` must pass. It is then moved with os.Rename (same folder, no quarantine
// flag: it is a program Sail starts after checking it) into <data>/tools/mpv/<version>/, and a receipt (version, zip
// SHA-256, SHA-256 over every file inside mpv.app) is sealed with the Keychain-backed protection and checked before
// every start. The official build needs macOS 15; on older systems an mpv the user installed with Homebrew is used.

const mpvMacNeedsLabel = "Needs macOS 15 or newer, or mpv installed with Homebrew"

const macMpvRepo = "mpv-player/mpv"

var macMpvTagRe = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// The Mac build has its own provider entry so downloadToolAsset accepts its URLs. Only darwin knows it, so the
// Windows tool groups and their checks are unchanged.
func init() { toolProviders["mpv-mac"] = macMpvRepo }

// macHomebrewMpv are the places Homebrew puts mpv (Apple Silicon first, then Intel).
var macHomebrewMpv = []string{"/opt/homebrew/bin/mpv", "/usr/local/bin/mpv"}

// realCPUIsArm reports Apple Silicon even when Sail runs under Rosetta.
var realCPUIsArm = func() bool {
	v, err := unix.SysctlUint32("hw.optional.arm64")
	return err == nil && v == 1
}

var macOSMajorOnce struct {
	sync.Once
	n int
}

// macOSMajor is the macOS major version (15 for 15.x), or 0 when it cannot be read.
var macOSMajor = func() int {
	macOSMajorOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/sw_vers", "-productVersion")
		env := []string{}
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "SYSTEM_VERSION_COMPAT=") {
				env = append(env, kv)
			}
		}
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			return
		}
		major, _ := strconv.Atoi(strings.SplitN(strings.TrimSpace(string(out)), ".", 2)[0])
		macOSMajorOnce.n = major
	})
	return macOSMajorOnce.n
}

// extractMacMpvZip reads the official zip with Go. It must hold exactly one file, mpv.tar.gz, at its top level;
// "__MACOSX/" entries (Finder metadata) are ignored and never applied, and any other entry is refused. The tarball is
// then unpacked into dest by extractMacMpvTarball. A zip that holds mpv.app directly is refused with a clear error
// (that layout has never been published; it would need its own checked unpacker).
func extractMacMpvZip(ctx context.Context, src, dest string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return errors.New("The mpv package could not be opened")
	}
	defer zr.Close()
	var tgz *zip.File
	for _, f := range zr.File {
		switch {
		case strings.HasPrefix(f.Name, "__MACOSX/"):
			continue
		case f.Name == "mpv.tar.gz" && f.Mode().IsRegular() && tgz == nil:
			tgz = f
		case f.Name == "mpv.app" || strings.HasPrefix(f.Name, "mpv.app/"):
			return errors.New("The mpv package holds mpv.app directly instead of mpv.tar.gz; Sail does not unpack that layout")
		default:
			return fmt.Errorf("The mpv package has an unexpected entry: %s", f.Name)
		}
	}
	if tgz == nil {
		return errors.New("The mpv package has no mpv.tar.gz")
	}
	if tgz.UncompressedSize64 == 0 || tgz.UncompressedSize64 > 1<<30 {
		return errors.New("The mpv package is not valid")
	}
	tmp := dest + ".tar.gz"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	rd, err := tgz.Open()
	if err != nil {
		out.Close()
		return errors.New("The mpv package could not be read")
	}
	n, err := io.Copy(out, io.LimitReader(toolContextReader{ctx, rd}, int64(tgz.UncompressedSize64)+1))
	rd.Close() // also checks the zip entry's CRC-32 once everything was read
	ce := out.Close()
	if err != nil || ce != nil || uint64(n) != tgz.UncompressedSize64 {
		return errors.New("The mpv package could not be extracted")
	}
	return extractMacMpvTarball(ctx, tmp, dest)
}

// codesignVerify checks the app's code signature, deep and strict.
var codesignVerify = func(app string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app).CombinedOutput()
	if err != nil {
		sailLogC("TOOLS", "mpv code signature check failed: %s", strings.TrimSpace(string(out)))
		return errors.New("The mpv app did not pass its code signature check and was discarded")
	}
	return nil
}

// macFileExists is true for an executable regular file (following symlinks, as Homebrew links its programs).
var macFileExists = func(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0
}

var macMpvFetchReleases = func(ctx context.Context) ([]ToolRelease, error) { return fetchToolReleases(ctx, "mpv-mac") }
var macMpvDownload = func(ctx context.Context, rel ToolRelease, dest string) error {
	return downloadToolAsset(ctx, "mpv-mac", rel, dest)
}
var macMpvLicenseFetch = fetchMpvLicenseFile

// selectMacMpvAsset picks mpv-v<version>-macos-15-arm.zip or ...-intel.zip from a release's asset names.
func selectMacMpvAsset(names []string, version string, arm bool) (string, error) {
	arch := "intel"
	if arm {
		arch = "arm"
	}
	want := "mpv-v" + strings.TrimPrefix(version, "v") + "-macos-15-" + arch + ".zip"
	for _, n := range names {
		if n == want {
			return n, nil
		}
	}
	return "", errors.New("This mpv release has no build for this Mac")
}

// macMpvReleases turns the provider's release list into stable Mac releases for this CPU, newest first.
func macMpvReleases(raw []toolProviderRelease) []ToolRelease {
	out := []ToolRelease{}
	arm := realCPUIsArm()
	for _, r := range raw {
		if r.Draft || r.Prerelease || !macMpvTagRe.MatchString(r.Tag) {
			continue
		}
		names := make([]string, 0, len(r.Assets))
		for _, a := range r.Assets {
			names = append(names, a.Name)
		}
		name, err := selectMacMpvAsset(names, r.Tag, arm)
		if err != nil {
			continue
		}
		for _, a := range r.Assets {
			if a.Name != name {
				continue
			}
			hash := strings.TrimPrefix(a.Digest, "sha256:")
			if !strings.HasPrefix(a.Digest, "sha256:") || !validManagedPackageID(hash) || a.Size <= 0 || a.Size > 200<<20 || !trustedToolAssetURL(a.URL, macMpvRepo) {
				break
			}
			out = append(out, ToolRelease{r.Tag, a.Name, a.URL, hash, r.Page, a.Size})
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return toolVersionNewer(out[i].Version, out[j].Version) })
	return out
}

func macMpvRoot() string {
	if macToolsRoot == "" {
		return ""
	}
	return filepath.Join(macToolsRoot, "mpv")
}

func macMpvReceiptPath() string { return filepath.Join(macMpvRoot(), "receipt.bin") }

type mpvMacReceipt struct{ Version, ZipSHA256, TreeSHA256 string }

func writeMacMpvReceipt(r mpvMacReceipt) error {
	root := macMpvRoot()
	if root == "" {
		return errors.New("no tools folder")
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sealed, err := protectLocal(b)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(root, ".receipt-")
	if err != nil {
		return err
	}
	_, err = tmp.Write(sealed)
	if err == nil {
		err = tmp.Sync()
	}
	if ce := tmp.Close(); err == nil {
		err = ce
	}
	if err == nil {
		err = os.Rename(tmp.Name(), macMpvReceiptPath())
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// readMacMpvReceipt opens the sealed receipt. A receipt that is not sealed is refused (unprotectLocal would pass
// plain data through as legacy text).
func readMacMpvReceipt() (mpvMacReceipt, error) {
	var r mpvMacReceipt
	if macMpvRoot() == "" {
		return r, errors.New("no tools folder")
	}
	p := macMpvReceiptPath()
	st, err := os.Lstat(p)
	if err != nil {
		return r, err
	}
	if !st.Mode().IsRegular() || st.Size() > 4096 {
		return r, errors.New("Invalid mpv receipt")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return r, err
	}
	if !bytes.HasPrefix(b, []byte(macProtectMagic)) {
		return r, errors.New("The mpv receipt is not sealed")
	}
	if b, err = unprotectLocal(b); err != nil {
		return r, err
	}
	if json.Unmarshal(b, &r) != nil || !macMpvTagRe.MatchString(r.Version) || !validManagedPackageID(r.ZipSHA256) || !validManagedPackageID(r.TreeSHA256) {
		return mpvMacReceipt{}, errors.New("Invalid mpv receipt")
	}
	return r, nil
}

func isMacLicenceName(name string) bool {
	l := strings.ToLower(name)
	return strings.HasPrefix(l, "license") || strings.HasPrefix(l, "copyright") || strings.HasPrefix(l, "copying")
}

// validateMacMpvTree checks an install folder: exactly mpv.app (a real folder) and at least one licence file, nothing
// else, and every symlink inside mpv.app stays inside it.
func validateMacMpvTree(root string) error { return validateMacMpvTreeWith(root, true) }

// validateMacMpvTreeWith is validateMacMpvTree for the unpacked release, which carries no licence file of its own.
func validateMacMpvTreeWith(root string, requireLicence bool) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	haveApp, licences := false, 0
	for _, e := range entries {
		st, err := os.Lstat(filepath.Join(root, e.Name()))
		if err != nil {
			return err
		}
		switch {
		case e.Name() == "mpv.app" && st.IsDir() && st.Mode()&os.ModeSymlink == 0:
			haveApp = true
		case isMacLicenceName(e.Name()) && st.Mode().IsRegular():
			licences++
		default:
			return fmt.Errorf("The mpv package has an unexpected entry: %s", e.Name())
		}
	}
	if !haveApp {
		return errors.New("The mpv package has no mpv.app")
	}
	if requireLicence && licences == 0 {
		return errors.New("The mpv package has no licence file")
	}
	app := filepath.Join(root, "mpv.app")
	realApp, err := filepath.EvalSymlinks(app)
	if err != nil {
		return err
	}
	count := 0
	return filepath.WalkDir(app, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if count++; count > 20000 {
			return errors.New("The mpv package has too many files")
		}
		switch t := d.Type(); {
		case t&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if filepath.IsAbs(target) {
				return fmt.Errorf("The mpv package has a link out of mpv.app: %s", target)
			}
			// Resolve the whole chain, not the link text: "x -> up/.." with "up -> ../.." looks inside but is not.
			// A link that does not resolve (dangling, or a loop) is refused too.
			resolved, err := filepath.EvalSymlinks(p)
			if err != nil {
				return fmt.Errorf("The mpv package has a link that does not resolve: %s", target)
			}
			rel, err := filepath.Rel(realApp, resolved)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("The mpv package has a link out of mpv.app: %s", target)
			}
		case t.IsDir(), t.IsRegular():
		default:
			return errors.New("The mpv package has an unexpected file type")
		}
		return nil
	})
}

// macTreeDigest is a SHA-256 over the sorted lines "relpath\tmode\tsize\tsha256" for files, "relpath\tlink\ttarget" for
// symlinks and "relpath\tdir\tmode" for folders inside app.
func macTreeDigest(app string) (string, error) {
	var lines []string
	err := filepath.WalkDir(app, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(app, p)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch m := info.Mode(); {
		case m&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			lines = append(lines, rel+"\tlink\t"+target)
		case m.IsDir():
			lines = append(lines, fmt.Sprintf("%s\tdir\t%o", rel, m.Perm()))
		case m.IsRegular():
			h, err := toolFileHash(p)
			if err != nil {
				return err
			}
			lines = append(lines, fmt.Sprintf("%s\t%o\t%d\t%s", rel, m.Perm(), info.Size(), h))
		default:
			return errors.New("The mpv package has an unexpected file type")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n") + "\n"))
	return hex.EncodeToString(sum[:]), nil
}

// realDirs makes every folder from base down to dir, refusing any part that is a symlink or not a folder.
func realDirs(base, dir string) error {
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("The mpv package has a path out of its folder")
	}
	cur := base
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			if err = os.Mkdir(cur, 0755); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return errors.New("The mpv package has a path through a link")
		}
	}
	return nil
}

// extractMacMpvTarball unpacks the mpv.tar.gz found inside the official zip: folders, regular files and symlinks only,
// no absolute or ".." paths, never through a symlink, with size and count limits. Symlink targets are checked
// afterwards by validateMacMpvTree.
func extractMacMpvTarball(ctx context.Context, src, dest string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(toolContextReader{ctx, f})
	if err != nil {
		return errors.New("The mpv package could not be opened")
	}
	defer gz.Close()
	if err := os.Mkdir(dest, 0755); err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var total int64
	count := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("The mpv package could not be read")
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "" || name == "." {
			continue
		}
		if count++; count > 20000 {
			return errors.New("The mpv package has too many files")
		}
		// "._name" entries are AppleDouble metadata that macOS tar writes beside a file with extended attributes.
		// They are not part of the app (codesign reports them as added files); the attributes they hold are also
		// in the PAX records, which restoreCodeSignatureXattrs uses.
		if strings.HasPrefix(filepath.Base(name), "._") && (h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA) {
			continue
		}
		if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || filepath.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") {
			return fmt.Errorf("The mpv package has an unsafe path: %s", h.Name)
		}
		target := filepath.Join(dest, name)
		if err := realDirs(dest, filepath.Dir(target)); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := realDirs(dest, target); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if h.Size < 0 || total+h.Size > 1<<30 {
				return errors.New("The mpv package is too large")
			}
			total += h.Size
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(h.Mode).Perm()&0755|0400)
			if err != nil {
				return err
			}
			n, err := io.Copy(out, io.LimitReader(toolContextReader{ctx, tr}, h.Size))
			ce := out.Close()
			if err != nil || ce != nil || n != h.Size {
				return errors.New("The mpv package could not be extracted")
			}
			if err := restoreCodeSignatureXattrs(target, h); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if h.Linkname == "" || filepath.IsAbs(h.Linkname) {
				return fmt.Errorf("The mpv package has a link out of mpv.app: %s", h.Linkname)
			}
			if err := os.Symlink(h.Linkname, target); err != nil {
				return err
			}
		default:
			return fmt.Errorf("The mpv package has an unexpected entry: %s", h.Name)
		}
	}
}

// restoreCodeSignatureXattrs puts back the code-signature attributes (com.apple.cs.*) the archive carries in its PAX
// records: files inside an app that are not programs (mpv.app has Contents/MacOS/.gitkeep) are signed through them,
// and codesign --verify fails without them. No other attribute is restored (quarantine, provenance and the like).
func restoreCodeSignatureXattrs(target string, h *tar.Header) error {
	vals := map[string][]byte{}
	for k, v := range h.PAXRecords {
		switch {
		case strings.HasPrefix(k, "LIBARCHIVE.xattr."):
			name := strings.TrimPrefix(k, "LIBARCHIVE.xattr.")
			if _, done := vals[name]; done {
				continue
			}
			b, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(v, "="))
			}
			if err != nil {
				return errors.New("The mpv package has an unreadable file attribute")
			}
			vals[name] = b
		case strings.HasPrefix(k, "SCHILY.xattr."):
			vals[strings.TrimPrefix(k, "SCHILY.xattr.")] = []byte(v) // raw bytes; preferred over the base64 copy
		}
	}
	for name, b := range vals {
		if !strings.HasPrefix(name, "com.apple.cs.") || len(b) > 1<<20 {
			continue
		}
		if err := unix.Setxattr(target, name, b, 0); err != nil {
			return fmt.Errorf("could not restore %s on %s: %v", name, filepath.Base(target), err)
		}
	}
	return nil
}

// clearQuarantineTree removes com.apple.quarantine from every entry, so macOS does not treat the checked player as a
// download the first time Sail starts it.
func clearQuarantineTree(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if _, e := unix.Lgetxattr(p, quarantineAttr, nil); e == unix.ENOATTR {
			return nil
		}
		e := unix.Lremovexattr(p, quarantineAttr)
		if e == unix.EACCES && d.Type()&fs.ModeSymlink == 0 {
			// A read-only file (the app has some) needs write permission for a moment.
			if info, ie := d.Info(); ie == nil && os.Chmod(p, info.Mode().Perm()|0200) == nil {
				e = unix.Lremovexattr(p, quarantineAttr)
				os.Chmod(p, info.Mode().Perm())
			}
		}
		if e != nil && e != unix.ENOATTR {
			return fmt.Errorf("could not clear the quarantine flag on %s: %v", filepath.Base(p), e)
		}
		return nil
	})
}

func mpvMacLicenseNotice(r ToolRelease) string {
	return fmt.Sprintf(`mpv (official macOS build) - third-party notice

Sail downloaded this player at your request from the official mpv release %s.
Archive: %s
Archive SHA-256 (checked before use): %s
Release page: %s
mpv source for this release: https://github.com/mpv-player/mpv/tree/%s

Licence: GNU General Public License. mpv is GPL version 2 or later (see Copyright for the parts that are also
available under the LGPL). The libraries built into mpv.app (FFmpeg and others) are free software under their own
licences, and the build as a whole is used under the GPL.
The licence texts are in LICENSE.GPL and Copyright next to this file (from the mpv source at the release above).
The GPL version 3 text is in the LICENSE file of Sail itself.
Only mpv.app is taken from the archive, and its code signature was checked before use. mpv is a separate program
that Sail starts; it is not part of Sail.
`, r.Version, r.Asset, r.SHA256, r.Page, r.Version)
}

func realDirChain(paths ...string) error {
	for _, p := range paths {
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return errors.New("Invalid managed tool directory")
		}
	}
	return nil
}

// verifyMacMpv checks the installed copy against its sealed receipt.
func verifyMacMpv() error {
	r, err := readMacMpvReceipt()
	if err != nil {
		return err
	}
	root := macMpvRoot()
	dir := filepath.Join(root, r.Version)
	if err := realDirChain(macToolsRoot, root, dir); err != nil {
		return err
	}
	if err := validateMacMpvTree(dir); err != nil {
		return err
	}
	d, err := macTreeDigest(filepath.Join(dir, "mpv.app"))
	if err != nil {
		return err
	}
	if d != r.TreeSHA256 {
		return errors.New("The installed mpv changed since it was checked")
	}
	return nil
}

// mpvMacInstalledCopy is the player inside the installed mpv.app when a sealed receipt names it (the full check is
// verifyMacMpv, run before every start).
func mpvMacInstalledCopy() (string, mpvMacReceipt, bool) {
	r, err := readMacMpvReceipt()
	if err != nil {
		return "", r, false
	}
	p := filepath.Join(macMpvRoot(), r.Version, "mpv.app", "Contents", "MacOS", "mpv")
	return p, r, macFileExists(p)
}

// mpvMacPlayerPath finds the player: the installed copy (macOS 15 or newer), then Homebrew's mpv.
func mpvMacPlayerPath() (path string, ok bool, reason string) {
	if macOSMajor() >= 15 {
		if p, _, found := mpvMacInstalledCopy(); found {
			return p, true, ""
		}
	}
	for _, p := range macHomebrewMpv {
		if macFileExists(p) {
			return p, true, ""
		}
	}
	if macOSMajor() < 15 {
		return "", false, mpvMacNeedsLabel
	}
	return "", false, "Not installed"
}

// mpvMacBlocked is the reason Watch now and Stream only cannot play here (macOS 13-14 with no Homebrew mpv: the
// official build needs macOS 15 and Sail cannot install it), or "" when a player is there or Sail can install one.
// It reads no receipt, so the page can ask it on every refresh.
func mpvMacBlocked() string {
	if !macMpvActive() || macOSMajor() >= 15 {
		return ""
	}
	if _, ok, reason := mpvMacPlayerPath(); !ok {
		return reason
	}
	return ""
}

// mpvMacInstalledVersion is the installed release, "installed" for a Homebrew mpv, or "".
func mpvMacInstalledVersion() string {
	p, ok, _ := mpvMacPlayerPath()
	if !ok {
		return ""
	}
	if c, r, found := mpvMacInstalledCopy(); found && c == p {
		return r.Version
	}
	return "installed"
}

// mpvMacIsInstalledCopy is true when p is inside Sail's own mpv folder (and so must pass verifyMacMpv).
func mpvMacIsInstalledCopy(p string) bool {
	root := macMpvRoot()
	return root != "" && strings.HasPrefix(p, root+string(filepath.Separator))
}

// installMpvDarwin installs the official build, or with want a given release. update is not read here: installMpv
// already returns early when a player is available and neither update nor want was asked for, so by the time this
// runs the newest (or wanted) release is installed unless that exact release is already in place and verifies.
func installMpvDarwin(ctx context.Context, want string, update bool) error {
	if macOSMajor() < 15 {
		return errors.New(mpvMacNeedsLabel)
	}
	root := macMpvRoot()
	if root == "" {
		return errors.New(errMpvMissing)
	}
	rels, err := macMpvFetchReleases(ctx)
	if err != nil || len(rels) == 0 {
		return errors.New("mpv could not be downloaded right now. Check the internet connection and try again.")
	}
	rel := rels[0]
	if want != "" {
		found := false
		for _, r := range rels {
			if r.Version == want || r.Version == "v"+want {
				rel, found = r, true
				break
			}
		}
		if !found {
			return errors.New("Selected stable release is no longer in the provider catalog")
		}
	}
	if r, e := readMacMpvReceipt(); e == nil && r.Version == rel.Version && verifyMacMpv() == nil {
		return nil
	}
	if !macMpvTagRe.MatchString(rel.Version) || !validManagedPackageID(rel.SHA256) || rel.Size <= 0 || rel.Size > 200<<20 {
		return errors.New("The mpv release is not valid")
	}
	for _, p := range []string{macToolsRoot, root} {
		if err := os.Mkdir(p, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if err := realDirChain(p); err != nil {
			return err
		}
	}
	if err := ensureToolDiskSpace(root, uint64(rel.Size)*3+(400<<20)); err != nil {
		return err
	}
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".stage-") || strings.HasPrefix(e.Name(), ".old-") {
				os.RemoveAll(filepath.Join(root, e.Name()))
			}
		}
	}
	toolProgressBegin([]string{"mpv"}, map[string]int64{"mpv": rel.Size})
	toolProgressSet("mpv", "downloading")
	stage, err := os.MkdirTemp(root, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	zip := filepath.Join(stage, "mpv.zip")
	if err := macMpvDownload(ctx, rel, zip); err != nil {
		return err
	}
	st, err := os.Stat(zip)
	if err != nil {
		return err
	}
	sum, err := toolFileHash(zip)
	if err != nil {
		return err
	}
	if sum != rel.SHA256 || st.Size() != rel.Size {
		return errors.New("The mpv download did not match its checksum and was discarded")
	}
	toolProgressSet("mpv", "checking")
	tree := filepath.Join(stage, "tree")
	if err := extractMacMpvZip(ctx, zip, tree); err != nil {
		return err
	}
	os.Remove(zip)
	if err := validateMacMpvTreeWith(tree, false); err != nil {
		return err
	}
	if err := clearQuarantineTree(tree); err != nil {
		return err
	}
	if err := codesignVerify(filepath.Join(tree, "mpv.app")); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	pkg := filepath.Join(stage, "pkg")
	if err := os.Mkdir(pkg, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(tree)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(tree, e.Name()), filepath.Join(pkg, e.Name())); err != nil {
			return err
		}
	}
	gpl, err := macMpvLicenseFetch(ctx, rel.Version, "LICENSE.GPL")
	if err != nil {
		return err
	}
	cp, err := macMpvLicenseFetch(ctx, rel.Version, "Copyright")
	if err != nil {
		return err
	}
	for name, b := range map[string][]byte{"LICENSE.GPL": gpl, "Copyright": cp, "LICENSE-NOTICE.txt": []byte(mpvMacLicenseNotice(rel))} {
		p := filepath.Join(pkg, name)
		if _, err := os.Lstat(p); err == nil {
			continue // the archive brought its own copy
		}
		if err := os.WriteFile(p, b, 0644); err != nil {
			return err
		}
	}
	if err := validateMacMpvTree(pkg); err != nil {
		return err
	}
	digest, err := macTreeDigest(filepath.Join(pkg, "mpv.app"))
	if err != nil {
		return err
	}
	dest := filepath.Join(root, rel.Version)
	aside := ""
	if _, err := os.Lstat(dest); err == nil {
		aside = filepath.Join(root, ".old-"+strconv.FormatInt(time.Now().UnixNano(), 10))
		if err := os.Rename(dest, aside); err != nil {
			return errors.New("A damaged tool folder could not be replaced. Close other programs that use it and try again")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	// putBack restores the set-aside same-version folder when the new one cannot be finished.
	putBack := func() {
		if aside != "" {
			if err := os.Rename(aside, dest); err != nil {
				sailLogC("TOOLS", "mpv: could not put the earlier folder back: %v", err)
			}
		}
	}
	// Same folder, so this is a plain rename: no copy and no quarantine flag (the publish helpers would add one).
	if err := os.Rename(pkg, dest); err != nil {
		putBack()
		return err
	}
	if err := writeMacMpvReceipt(mpvMacReceipt{Version: rel.Version, ZipSHA256: rel.SHA256, TreeSHA256: digest}); err != nil {
		os.RemoveAll(dest)
		putBack()
		return err
	}
	// Older releases and set-aside folders go only after the receipt names the new one.
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			n := e.Name()
			if (macMpvTagRe.MatchString(n) && n != rel.Version) || strings.HasPrefix(n, ".old-") {
				os.RemoveAll(filepath.Join(root, n))
			}
		}
	}
	toolProgressSet("mpv", "done")
	sailLogC("TOOLS", "mpv %s installed for macOS (%s)", rel.Version, rel.SHA256)
	return nil
}
