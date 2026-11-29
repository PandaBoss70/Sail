package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Only files needed by the chosen tool group are staged. Existing runtime files
// are never edited in place. Archives cannot introduce links or traversal.
func stageToolPackage(id, asset, destination, expectedHash string) error {
	return stageToolPackageContext(context.Background(), id, asset, destination, expectedHash)
}

type toolContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r toolContextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.reader.Read(b)
}
func stageToolPackageContext(ctx context.Context, id, asset, destination, expectedHash string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	f, e := os.Open(asset)
	if e != nil {
		return e
	}
	defer f.Close()
	snapshot, e := os.CreateTemp(filepath.Dir(destination), ".sail-tool-archive-")
	if e != nil {
		return e
	}
	defer os.Remove(snapshot.Name())
	defer snapshot.Close()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(snapshot, h), io.LimitReader(toolContextReader{ctx, f}, (512<<20)+1))
	if e != nil || n > 512<<20 {
		return errors.New("External tool package exceeds size limit")
	}
	if hex.EncodeToString(h.Sum(nil)) != strings.ToLower(expectedHash) {
		return errors.New("External tool package checksum mismatch")
	}
	if e = os.Mkdir(destination, 0700); e != nil {
		return e
	}
	success := false
	defer func() {
		if !success {
			os.RemoveAll(destination)
		}
	}()
	if id == "yt-dlp" {
		_, e = snapshot.Seek(0, 0)
		if e == nil {
			e = copyToolReader(toolContextReader{ctx, snapshot}, filepath.Join(destination, "yt-dlp.exe"), 128<<20)
		}
		if e != nil {
			return e
		}
		success = true
		return nil
	}
	if id != "deno" && id != "ffmpeg" && id != "m3u8dl" {
		return errors.New("Unknown external tool")
	}
	z, e := zip.NewReader(snapshot, n)
	if e != nil {
		return e
	}

	if len(z.File) > 5000 {
		return errors.New("External tool archive has too many files")
	}
	seen := map[string]bool{}
	var total uint64
	dllCount := 0
	for _, entry := range z.File {
		if e := ctx.Err(); e != nil {
			return e
		}
		raw := strings.ReplaceAll(entry.Name, "\\", "/")
		clean := path.Clean(raw)
		for _, part := range strings.Split(strings.TrimSuffix(raw, "/"), "/") {
			if !safeToolPathPart(part) {
				return errors.New("Unsafe external tool archive entry")
			}
		}
		if strings.HasPrefix(clean, "/") || entry.Mode()&os.ModeSymlink != 0 || !entry.Mode().IsRegular() && !entry.FileInfo().IsDir() {
			return errors.New("Unsafe external tool archive entry")
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		base := path.Base(clean)
		lower := strings.ToLower(base)
		parts := strings.Split(clean, "/")
		binLayout := len(parts) == 3 && strings.HasPrefix(parts[0], "ffmpeg-") && parts[1] == "bin"
		allow := id == "deno" && clean == "deno.exe" || id == "m3u8dl" && clean == "N_m3u8DL-RE.exe" || id == "ffmpeg" && binLayout && (lower == "ffmpeg.exe" || lower == "ffprobe.exe" || regexp.MustCompile(`^(avcodec|avdevice|avfilter|avformat|avutil|swresample|swscale|postproc)-[0-9]+\.dll$`).MatchString(lower))
		if strings.HasSuffix(lower, ".dll") && !allow {
			return errors.New("Unexpected external tool library")
		}

		licenseFile := id == "ffmpeg" && len(parts) == 2 && strings.HasPrefix(parts[0], "ffmpeg-") && (lower == "license" || lower == "readme.txt")
		if licenseFile {
			allow = true
		}
		if !allow {
			continue
		}
		if seen[lower] {
			return errors.New("External tool archive has duplicate runtime files")
		}
		seen[lower] = true
		if entry.UncompressedSize64 > 256<<20 {
			return errors.New("External tool archive entry exceeds size limit")
		}
		total += entry.UncompressedSize64
		if total > 1024<<20 {
			return errors.New("External tool archive exceeds extracted size limit")
		}
		if strings.HasSuffix(lower, ".dll") {
			dllCount++
		}
		reader, e := entry.Open()
		if e != nil {
			return e
		}
		target, e := os.OpenFile(filepath.Join(destination, lower), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if e != nil {
			reader.Close()
			return e
		}
		n, e := io.Copy(target, io.LimitReader(toolContextReader{ctx, reader}, int64(entry.UncompressedSize64)+1))
		closeErr := target.Close()
		reader.Close()
		if e != nil || closeErr != nil || uint64(n) != entry.UncompressedSize64 {
			return errors.New("External tool archive extraction failed")
		}
	}
	if id == "m3u8dl" && !seen["n_m3u8dl-re.exe"] || id == "deno" && !seen["deno.exe"] || id == "ffmpeg" && (!seen["ffmpeg.exe"] || !seen["ffprobe.exe"] || dllCount < 1) {
		return errors.New("External tool package is incomplete")
	}
	success = true
	return nil
}
func safeToolPathPart(s string) bool {
	if s == "" || s == "." || s == ".." || strings.TrimRight(s, " .") != s || strings.ContainsAny(s, ":<>\"|?*\x00") {
		return false
	}
	base := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
	return !regexp.MustCompile(`^(CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])$`).MatchString(base)
}
func copyToolReader(reader io.Reader, destination string, limit int64) error {
	out, e := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if e != nil {
		return e
	}
	n, e := io.Copy(out, io.LimitReader(reader, limit+1))
	ce := out.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if n > limit {
		return errors.New("External tool file exceeds size limit")
	}
	return nil
}

// Reject the wrong architecture before any downloaded executable is launched.
func validateToolPE(path string) error {
	p, e := pe.Open(path)
	if e != nil {
		return errors.New("Invalid Windows x64 tool executable")
	}
	defer p.Close()
	_, is64 := p.OptionalHeader.(*pe.OptionalHeader64)
	if p.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || !is64 || p.Characteristics&pe.IMAGE_FILE_DLL != 0 || p.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || len(p.Sections) == 0 {
		return errors.New("Invalid Windows x64 tool executable")
	}
	return nil
}
