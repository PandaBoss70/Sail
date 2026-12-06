package main

import (
	"mime"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// repairMojibake restores a UTF-8 name that was read one byte per character (Latin-1), as some browsers hand over
// response headers. Only a name made of such characters that forms valid UTF-8 changes.
func repairMojibake(name string) string {
	ascii := true
	for _, r := range name {
		if r > 0xFF {
			return name
		}
		if r > 0x7F {
			ascii = false
		}
	}
	if ascii {
		return name
	}
	raw := make([]byte, 0, len(name))
	for _, r := range name {
		raw = append(raw, byte(r))
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	return name
}

// isReservedDeviceName reports Windows device names (CON, PRN, AUX, NUL, COM1-9, LPT1-9) for the part before the
// first dot. Ordinary names that merely start with COM or LPT (such as "company.pdf") are not reserved.
func isReservedDeviceName(stem string) bool {
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9'
}

// truncateKeepExtension shortens a name to max runes and keeps a short extension.
func truncateKeepExtension(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	ext := filepath.Ext(s)
	if ext == "" || len([]rune(ext)) > 16 || len([]rune(ext)) >= max {
		return string(r[:max])
	}
	stem := []rune(strings.TrimSuffix(s, ext))
	cut := max - len([]rune(ext))
	if cut > len(stem) {
		cut = len(stem)
	}
	return strings.TrimRight(string(stem[:cut]), ". ") + ext
}

// parseDispositionName reads the file name of a Content-Disposition header. The extended form (RFC 5987, UTF-8 or
// ISO-8859-1) wins over the plain one. Headers that the strict parser rejects, such as an unquoted name with
// non-ASCII letters, are read leniently.
func parseDispositionName(h string) string {
	if strings.TrimSpace(h) == "" {
		return ""
	}
	var plain, extended string
	if _, params, err := mime.ParseMediaType(h); err == nil {
		plain = params["filename"]
		extended = params["filename*"]
	}
	if plain == "" && extended == "" {
		i := strings.Index(h, ";")
		for i >= 0 && i < len(h) {
			rest := h[i+1:]
			end := len(rest)
			key, val := "", ""
			if eq := strings.Index(rest, "="); eq >= 0 {
				key = strings.ToLower(strings.TrimSpace(rest[:eq]))
				v := strings.TrimLeft(rest[eq+1:], " ")
				if strings.HasPrefix(v, "\"") {
					j := 1
					var b strings.Builder
					for j < len(v) && v[j] != '"' {
						if v[j] == '\\' && j+1 < len(v) {
							j++
						}
						b.WriteByte(v[j])
						j++
					}
					val = b.String()
					end = eq + 1 + (len(rest[eq+1:]) - len(v)) + j + 1
				} else {
					if semi := strings.Index(v, ";"); semi >= 0 {
						v = v[:semi]
					}
					val = strings.TrimSpace(v)
					end = eq + 1 + (len(rest[eq+1:]) - len(strings.TrimLeft(rest[eq+1:], " "))) + len(v)
				}
			}
			switch key {
			case "filename":
				plain = val
			case "filename*":
				extended = val
			}
			next := strings.Index(rest[min(end, len(rest)):], ";")
			if next < 0 {
				break
			}
			i += 1 + min(end, len(rest)) + next
		}
	}
	if extended != "" {
		if v := decodeExtValue(extended); v != "" {
			return v
		}
	}
	return plain
}

func decodeExtValue(v string) string {
	if !strings.Contains(v, "'") {
		return v // already decoded by the strict parser
	}
	parts := strings.SplitN(v, "'", 3)
	if len(parts) != 3 {
		return ""
	}
	raw, err := url.PathUnescape(parts[2])
	if err != nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(parts[0])) {
	case "utf-8", "utf8", "":
		if utf8.ValidString(raw) {
			return raw
		}
	case "iso-8859-1", "latin1":
		out := make([]rune, 0, len(raw))
		for i := 0; i < len(raw); i++ {
			out = append(out, rune(raw[i]))
		}
		return string(out)
	}
	return ""
}

// nameWithMIMEExtension gives a name without an extension the extension of the type the server sent. It returns ""
// when the name keeps itself (it has an extension, or the type says nothing).
func nameWithMIMEExtension(name, kind string) string {
	if name == "" || filepath.Ext(name) != "" {
		return ""
	}
	k := strings.ToLower(strings.TrimSpace(strings.Split(kind, ";")[0]))
	preferred := map[string]string{
		"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp", "image/svg+xml": ".svg",
		"video/mp4": ".mp4", "audio/mpeg": ".mp3", "audio/mp4": ".m4a", "application/zip": ".zip",
		"application/x-zip-compressed": ".zip", "application/x-7z-compressed": ".7z", "application/vnd.rar": ".rar",
		"application/x-rar-compressed": ".rar", "application/gzip": ".gz", "application/pdf": ".pdf",
		"application/x-msdownload": ".exe", "application/x-msi": ".msi", "application/json": ".json",
		"application/vnd.microsoft.portable-executable": ".exe", "application/x-dosexec": ".exe", "application/x-msdos-program": ".exe",
		"application/vnd.ms-cab-compressed": ".cab", "application/x-iso9660-image": ".iso", "application/x-tar": ".tar",
		"application/x-xz": ".xz", "application/x-bzip2": ".bz2", "application/vnd.android.package-archive": ".apk",
		"application/x-ms-installer": ".msi", "application/x-msix": ".msix", "application/msix": ".msix",
		"application/vnd.ms-appx": ".appx",
	}
	ext := preferred[k]
	if ext == "" {
		switch k {
		case "", "file", "text/plain", "text/html", "application/octet-stream", "binary/octet-stream", "application/force-download":
			return ""
		}
		exts, err := mime.ExtensionsByType(k)
		if err != nil || len(exts) == 0 {
			return ""
		}
		ext = exts[0]
	}
	return safeName(name + ext)
}
