package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Update ZIP verification (preparation only). An update ZIP holds the program
// and update-manifest.json. Nothing is applied here: replacing a running
// program, rollback and the restart are native-Windows steps that are NOT built.
// This only decides whether a ZIP is well formed and matches its manifest.
type updateManifest struct {
	Name    string `json:"name"`    // must be "sail-update"
	Version string `json:"version"` // dotted numbers, e.g. 0.7.2
	Edition string `json:"edition"` // guest or owner
	Arch    string `json:"arch"`    // x64 or x86
	Files   []struct {
		Path   string `json:"path"` // only "Sail.exe"
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
}

const (
	updateMaxProgram  = 200 << 20
	updateMaxManifest = 64 << 10
)

func versionNewer(have, want string) (bool, error) {
	a, b := strings.Split(have, "."), strings.Split(want, ".")
	if len(a) > 4 || len(b) > 4 {
		return false, errors.New("Invalid version")
	}
	for _, p := range append(append([]string{}, a...), b...) {
		if n, e := strconv.Atoi(p); e != nil || n < 0 || strings.ContainsAny(p, "+- ") {
			return false, errors.New("Invalid version")
		}
	}
	for i := 0; i < 4; i++ {
		x, y := 0, 0
		var e1, e2 error
		if i < len(a) {
			x, e1 = strconv.Atoi(a[i])
		}
		if i < len(b) {
			y, e2 = strconv.Atoi(b[i])
		}
		if e1 != nil || e2 != nil || x < 0 || y < 0 {
			return false, errors.New("Invalid version")
		}
		if y != x {
			return y > x, nil
		}
	}
	return false, nil
}

// looksLikeWindowsProgram: MZ header, PE signature at e_lfanew, machine and optional-header magic
// match the arch, the section table is inside the first bytes, and no section's raw data runs
// past the file size. This is a format sanity check (it catches truncation and wrong-arch files);
// it is NOT proof that the program is genuine or safe.
func looksLikeWindowsProgram(b []byte, arch string, size int64) bool {
	if len(b) < 0x40 || b[0] != 'M' || b[1] != 'Z' {
		return false
	}
	u16 := func(o int) int { return int(b[o]) | int(b[o+1])<<8 }
	u32 := func(o int) int64 { return int64(b[o]) | int64(b[o+1])<<8 | int64(b[o+2])<<16 | int64(b[o+3])<<24 }
	off := int(u32(0x3c))
	if off < 0x40 || off+24 > len(b) || string(b[off:off+4]) != "PE\x00\x00" {
		return false
	}
	machine, nsec, optSize := u16(off+4), u16(off+6), u16(off+20)
	if !(arch == "x64" && machine == 0x8664 || arch == "x86" && machine == 0x14c) {
		return false
	}
	opt := off + 24
	if optSize < 2 || opt+2 > len(b) {
		return false
	}
	magic := u16(opt)
	if arch == "x64" && magic != 0x20b || arch == "x86" && magic != 0x10b {
		return false
	}
	if nsec < 1 || nsec > 96 {
		return false
	}
	st := opt + optSize
	if st+nsec*40 > len(b) {
		return false
	}
	for i := 0; i < nsec; i++ {
		s := st + i*40
		if u32(s+16)+u32(s+20) > size {
			return false
		}
	}
	return true
}

// The structural checks alone are INTEGRITY ONLY. The edition, arch, version and hash all come from the ZIP itself, so this
// detects corruption and obvious mix-ups. It does NOT prove who made the update (no
// signature, no trusted publisher) and does not stop a downgrade labelled as newer.
// It must not be used to apply anything until authenticity is designed and approved.
//
// verifyUpdateWith checks the ZIP at path against this program's version,
// edition and architecture. It reads only; it never extracts to disk.
// verifyUpdateWith runs every structural check and calls sigCheck on the exact manifest bytes and
// the optional signature entry. There is deliberately NO production caller without a real signature
// check: the only unsigned caller is in a _test.go file.
func verifyUpdateWith(path, haveVersion, edition, arch string, sigCheck func(manifest []byte, sig *zip.File) error) (*updateManifest, error) {
	if sigCheck == nil {
		return nil, errors.New("No signature check supplied")
	}
	zr, e := zip.OpenReader(path)
	if e != nil {
		return nil, errors.New("Not a valid update ZIP")
	}
	defer zr.Close()
	var mf *zip.File
	var prog *zip.File
	var sig *zip.File
	for _, f := range zr.File {
		switch f.Name {
		case "update-manifest.json":
			if mf != nil {
				return nil, errors.New("Duplicate manifest")
			}
			mf = f
		case "update-manifest.sig":
			if sig != nil {
				return nil, errors.New("Duplicate signature")
			}
			sig = f
		case "Sail.exe":
			if prog != nil {
				return nil, errors.New("Duplicate program")
			}
			prog = f
		default:
			return nil, errors.New("Unexpected file in update ZIP")
		}
	}
	if mf == nil || prog == nil {
		return nil, errors.New("Update ZIP is incomplete")
	}
	if mf.UncompressedSize64 > updateMaxManifest || prog.UncompressedSize64 > updateMaxProgram {
		return nil, errors.New("Update ZIP is too large")
	}
	rc, e := mf.Open()
	if e != nil {
		return nil, errors.New("Manifest unreadable")
	}
	raw, e := io.ReadAll(io.LimitReader(rc, updateMaxManifest+1))
	rc.Close()
	if e != nil || len(raw) > updateMaxManifest {
		return nil, errors.New("Manifest unreadable")
	}
	if e := sigCheck(raw, sig); e != nil {
		return nil, e
	}
	var m updateManifest
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if strictJSONOnce(raw) != nil || d.Decode(&m) != nil || m.Name != "sail-update" || len(m.Files) != 1 || m.Files[0].Path != "Sail.exe" {
		return nil, errors.New("Manifest is not valid")
	}
	if m.Edition != edition || m.Arch != arch {
		return nil, errors.New("This update is for a different edition or architecture")
	}
	if newer, e := versionNewer(haveVersion, m.Version); e != nil || !newer {
		return nil, errors.New("This update is not newer than the installed version")
	}
	if m.Files[0].Size != int64(prog.UncompressedSize64) {
		return nil, errors.New("Program size does not match the manifest")
	}
	pr, e := prog.Open()
	if e != nil {
		return nil, errors.New("Program unreadable")
	}
	defer pr.Close()
	head := make([]byte, 4096)
	hn, _ := io.ReadFull(pr, head)
	head = head[:hn]
	if !looksLikeWindowsProgram(head, arch, m.Files[0].Size) {
		return nil, errors.New("Program is not a Windows executable for this architecture")
	}
	h := sha256.New()
	h.Write(head)
	n, e := io.Copy(h, io.LimitReader(pr, updateMaxProgram+1))
	n += int64(len(head))
	if e != nil || n != m.Files[0].Size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), m.Files[0].SHA256) {
		return nil, errors.New("Program does not match the manifest")
	}
	return &m, nil
}

type ed25519PublicKey = ed25519.PublicKey

// openZipProgram returns a reader for the Sail.exe entry (the caller closes it).
func openZipProgram(path string) (io.ReadCloser, error) {
	zr, e := zip.OpenReader(path)
	if e != nil {
		return nil, errors.New("Not a valid update ZIP")
	}
	for _, f := range zr.File {
		if f.Name == "Sail.exe" {
			rc, e := f.Open()
			if e != nil {
				zr.Close()
				return nil, errors.New("Program unreadable")
			}
			return &zipProgram{rc, zr}, nil
		}
	}
	zr.Close()
	return nil, errors.New("Update ZIP is incomplete")
}

type zipProgram struct {
	io.ReadCloser
	zr *zip.ReadCloser
}

func (z *zipProgram) Close() error { z.ReadCloser.Close(); return z.zr.Close() }

// The signed message is a fixed label plus the exact bytes of update-manifest.json, which in
// turn carries version, edition, arch and the program's sha256. Changing any of them, or
// swapping the program, invalidates the signature. A signed older version is still older: the
// "strictly newer than installed" rule applies after the signature check.
func updateSignedMessage(manifest []byte) []byte {
	return append([]byte("sail-update-v1\n"), manifest...)
}

// updatePublisherKeys is the compiled-in trust root. It is EMPTY on purpose: no production
// signing key exists or was requested, so verifyUpdateTrusted always refuses in a real build.
// Tests pass their own generated keys to verifyUpdateCore. The real key, who holds it and how
// it is rotated are user-owned decisions, needed only when updates are actually released.
var updatePublisherKeys []ed25519.PublicKey

func verifyUpdateTrusted(path, haveVersion, edition, arch string) (*updateManifest, error) {
	return verifyUpdateCore(path, haveVersion, edition, arch, updatePublisherKeys)
}

func verifyUpdateCore(path, haveVersion, edition, arch string, keys []ed25519.PublicKey) (*updateManifest, error) {
	return verifyUpdateWith(path, haveVersion, edition, arch, func(manifest []byte, sig *zip.File) error {
		if len(keys) == 0 {
			return errors.New("No update publisher key is configured, so updates cannot be trusted")
		}
		if sig == nil || sig.UncompressedSize64 > 1024 {
			return errors.New("Update is not signed")
		}
		sr, e := sig.Open()
		if e != nil {
			return errors.New("Signature unreadable")
		}
		sb, e := io.ReadAll(io.LimitReader(sr, 1025))
		sr.Close()
		raw64, de := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sb)))
		if e != nil || de != nil || len(raw64) != ed25519.SignatureSize {
			return errors.New("Signature is not valid")
		}
		okSig := false
		for _, k := range keys {
			if len(k) == ed25519.PublicKeySize && ed25519.Verify(k, updateSignedMessage(manifest), raw64) {
				okSig = true
			}
		}
		if !okSig {
			return errors.New("Signature does not match a trusted publisher")
		}
		return nil
	})
}

// updateManifestKeys is the exact, byte-equal key allowlist (no case or Unicode folding).
var updateManifestKeys = map[string]bool{"name": true, "version": true, "edition": true, "arch": true, "files": true, "path": true, "size": true, "sha256": true}

// strictJSONOnce accepts exactly one JSON object followed only by whitespace, with no duplicate
// object keys at any depth (Go's decoder silently keeps the last duplicate).
func strictJSONOnce(raw []byte) error {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	var walk func() error
	walk = func() error {
		t, e := d.Token()
		if e != nil {
			return e
		}
		switch v := t.(type) {
		case json.Delim:
			if v == '{' {
				seen := map[string]bool{}
				for d.More() {
					k, e := d.Token()
					if e != nil {
						return e
					}
					ks, _ := k.(string)
					if !updateManifestKeys[ks] {
						return errors.New("manifest key not in the exact allowlist")
					}
					if seen[ks] {
						return errors.New("duplicate key")
					}
					seen[ks] = true
					if e := walk(); e != nil {
						return e
					}
				}
				_, e := d.Token()
				return e
			}
			for d.More() {
				if e := walk(); e != nil {
					return e
				}
			}
			_, e := d.Token()
			return e
		}
		return nil
	}
	if e := walk(); e != nil {
		return e
	}
	if _, e := d.Token(); e != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}
