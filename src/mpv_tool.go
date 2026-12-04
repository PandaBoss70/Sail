package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bodgit/sevenzip"
)

// mpv is the player for torrent streaming. Sail downloads the shinchiro Windows x64 build of mpv (the provider
// publishes only .7z archives) from its GitHub release, checks the SHA-256 that GitHub reports for the asset, and
// copies only mpv.exe plus its licence texts into the Sail tools folder. This build is licensed under the GNU GPL:
// mpv is GPLv2 or later and its FFmpeg is built with --enable-gpl --enable-version3.
var mpvAssetRe = regexp.MustCompile(`^mpv-x86_64-[0-9]{8}-git-[0-9a-f]{7,40}\.7z$`)
var mpvCommitRe = regexp.MustCompile(`-git-([0-9a-f]{7,40})\.7z$`)

const mpvExtractLimit = 400 << 20

var mpvInstallMu sync.Mutex

// mpvLicenseNotice is written next to mpv.exe so the licence travels with the program.
func mpvLicenseNotice(r ToolRelease, commit string) string {
	return fmt.Sprintf(`mpv (Windows x64 build) - third-party notice

Sail downloaded this player at your request from the shinchiro mpv-winbuild-cmake release %s.
Archive: %s
Archive SHA-256 (checked before use): %s
Release page: %s
mpv source for this build: https://github.com/mpv-player/mpv/tree/%s
Build scripts and the source of every library in the build: https://github.com/shinchiro/mpv-winbuild-cmake

Licence: GNU General Public License. mpv is GPL version 2 or later. This build includes FFmpeg compiled with
--enable-gpl and --enable-version3 (x264, x265 and others), so the build as a whole is used under GPL version 3 or
later. There is no LGPL variant of this build.
The licence texts are in mpv-LICENSE.GPL and mpv-Copyright.txt next to this file (from the mpv source at the commit
above). The GPL version 3 text is in the LICENSE file of Sail itself.
Only mpv.exe is taken from the archive. mpv is a separate program that Sail starts; it is not part of Sail.
`, r.Version, r.Asset, r.SHA256, r.Page, commit)
}

// extractMpv7z copies mpv.exe, and nothing else, from the verified archive into dest.
func extractMpv7z(ctx context.Context, archive, dest string) error {
	z, err := sevenzip.OpenReader(archive)
	if err != nil {
		return errors.New("The mpv package could not be opened")
	}
	defer z.Close()
	if len(z.File) > 5000 {
		return errors.New("The mpv package has too many files")
	}
	found := false
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.Name != "mpv.exe" {
			continue
		}
		if found || f.Mode().IsDir() || !f.Mode().IsRegular() || f.UncompressedSize == 0 || f.UncompressedSize > mpvExtractLimit {
			return errors.New("The mpv package is not valid")
		}
		rd, err := f.Open()
		if err != nil {
			return errors.New("The mpv package could not be read")
		}
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			rd.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(toolContextReader{ctx, rd}, int64(f.UncompressedSize)+1))
		ce := out.Close()
		rd.Close()
		if err != nil || ce != nil || uint64(n) != f.UncompressedSize {
			return errors.New("The mpv package could not be extracted")
		}
		found = true
	}
	if !found {
		return errors.New("The mpv package has no mpv.exe")
	}
	return nil
}

func fetchMpvLicenseFile(ctx context.Context, commit, name string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://raw.githubusercontent.com/mpv-player/mpv/"+commit+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("licence redirect refused")
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("The mpv licence text could not be downloaded")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(b) == 0 || len(b) > 1<<20 {
		return nil, errors.New("The mpv licence text is not valid")
	}
	return b, nil
}

// ensureMpv installs mpv into the tools folder when it is not there. It is safe to call from several places.
func ensureMpv(ctx context.Context) error { return installMpv(ctx, "", false, false) }

// mpvVersionFile records which release is installed, so External tools can show it and offer updates.
func mpvVersionFile() string { return filepath.Join(filepath.Dir(mpvPath()), "mpv-version.txt") }

// mpvInstalledVersion is "" when mpv is not installed, and "installed" for a copy without a version note.
func mpvInstalledVersion() string {
	if _, ok := mpvRegistryInstalled(); !ok && macMpvActive() {
		return mpvMacInstalledVersion()
	}
	if s, ok := mpvRegistryInstalled(); ok {
		if _, err := os.Stat(filepath.Join(mpvPackageDir(mpvRoot, s.ID), "mpv.exe")); err == nil {
			return s.Version
		}
	}
	if _, err := os.Stat(mpvPath()); err != nil {
		return ""
	}
	if b, err := os.ReadFile(mpvVersionFile()); err == nil {
		if v := strings.TrimSpace(string(b)); regexp.MustCompile(`^[0-9]{8}$`).MatchString(v) {
			return v
		}
	}
	return "installed"
}

// installMpv installs mpv, or with update replaces an older copy. appendRow adds mpv to the progress list that the
// other tools already fill.
func installMpv(ctx context.Context, want string, update, appendRow bool) error {
	mpvInstallMu.Lock()
	defer mpvInstallMu.Unlock()
	if torrentPlayerAvailable() && !update && want == "" {
		return nil
	}
	if runtime.GOOS == "darwin" {
		return installMpvDarwin(ctx, want, update)
	}
	if runtime.GOOS != "windows" {
		return errors.New(errMpvMissing)
	}
	releases, err := fetchToolReleases(ctx, "mpv")
	if err != nil || len(releases) == 0 {
		return errors.New("mpv could not be downloaded right now. Check the internet connection and try again.")
	}
	rel := releases[0]
	if want != "" {
		found := false
		for _, r := range releases {
			if r.Version == want {
				rel, found = r, true
				break
			}
		}
		if !found {
			return errors.New("Selected stable release is no longer in the provider catalog")
		}
	}
	if _, inReg := mpvRegistryInstalled(); (update || want != "") && mpvInstalledVersion() == rel.Version && (inReg || mpvRoot == "") {
		return nil
	}
	if appendRow {
		toolProgressAppend("mpv", "mpv", rel.Size)
	}
	toolProgressSet("mpv", "downloading")
	m := mpvCommitRe.FindStringSubmatch(rel.Asset)
	if m == nil || rel.Size <= 0 || rel.Size > 200<<20 {
		return errors.New("The mpv release is not valid")
	}
	if mpvRoot != "" {
		if err := installMpvToRegistry(ctx, mpvRoot, rel, m[1]); err != nil {
			return err
		}
		toolProgressSet("mpv", "done")
		sailLogC("TOOLS", "mpv %s installed in the managed tools folder (%s)", rel.Version, rel.SHA256)
		return nil
	}
	dir := filepath.Dir(mpvPath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := ensureToolDiskSpace(dir, uint64(rel.Size)+(400<<20)+(64<<20)); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".mpv-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	archive := filepath.Join(stage, "mpv.7z")
	if err := downloadToolAsset(ctx, "mpv", rel, archive); err != nil {
		return err
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, toolContextReader{ctx, f})
	f.Close()
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != rel.SHA256 {
		return errors.New("The mpv download did not match its checksum and was discarded")
	}
	exe := filepath.Join(stage, "mpv.exe")
	if err := extractMpv7z(ctx, archive, exe); err != nil {
		return err
	}
	if err := validateToolPE(exe); err != nil {
		return err
	}
	gpl, err := fetchMpvLicenseFile(ctx, m[1], "LICENSE.GPL")
	if err != nil {
		return err
	}
	copyright, err := fetchMpvLicenseFile(ctx, m[1], "Copyright")
	if err != nil {
		return err
	}
	for name, b := range map[string][]byte{"mpv-LICENSE.GPL": gpl, "mpv-Copyright.txt": copyright, "mpv-NOTICE.txt": []byte(mpvLicenseNotice(rel, m[1]))} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			return err
		}
	}
	// mpv.exe goes last, so a half install is never mistaken for a finished one.
	if err := os.Rename(exe, mpvPath()); err != nil {
		return err
	}
	os.WriteFile(mpvVersionFile(), []byte(rel.Version), 0600)
	toolProgressSet("mpv", "done")
	sailLogC("TOOLS", "mpv %s installed (%s)", rel.Version, rel.SHA256)
	return nil
}
