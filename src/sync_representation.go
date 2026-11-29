package main

import (
	"errors"
	"mime"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Metadata describes the server's claimed representation, not verified bytes.
// Even a matching descriptor does not authorize a download or replacement.
type sailSyncRepresentation struct{ MediaType, Disposition, Filename string }

func syncRepresentation(h http.Header) (sailSyncRepresentation, error) {
	var v sailSyncRepresentation
	bad := errors.New("Synchronization representation needs review")
	// Reject repeated fields, even when values agree or map casing differs.
	for _, key := range []string{"Content-Type", "Content-Disposition"} {
		count := 0
		for k, values := range h {
			if strings.EqualFold(k, key) {
				count += len(values)
			}
		}
		if count > 1 {
			return v, bad
		}
	}
	ct := h.Get("Content-Type")
	if len(ct) > 2048 || !utf8.ValidString(ct) {
		return v, bad
	}
	if ct != "" {
		mt, _, e := mime.ParseMediaType(ct)
		if e != nil {
			return v, bad
		}
		v.MediaType = strings.ToLower(mt)
	}
	cd := h.Get("Content-Disposition")
	if len(cd) > 4096 || !utf8.ValidString(cd) {
		return v, bad
	}
	if cd != "" {
		disposition, p, e := mime.ParseMediaType(cd)
		if e != nil {
			return v, bad
		}
		v.Disposition = strings.ToLower(disposition)
		v.Filename = p["filename"]
	}
	if len(v.Filename) > 512 || strings.ContainsAny(v.Filename, "/\\\x00\r\n") || v.Filename == "." || v.Filename == ".." {
		return sailSyncRepresentation{}, bad
	}
	// This is comparison metadata, never a destination. Unsafe display/path
	// forms require review rather than being silently rewritten.
	for _, r := range v.Filename {
		if unicode.IsControl(r) || (unicode.In(r, unicode.Cf) && r != '\u200c' && r != '\u200d') {
			return sailSyncRepresentation{}, bad
		}
	}
	if strings.ContainsAny(v.Filename, `<>:"|?*`) || strings.TrimRight(v.Filename, ". ") != v.Filename {
		return sailSyncRepresentation{}, bad
	}
	stem := strings.ToUpper(strings.SplitN(v.Filename, ".", 2)[0])
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || (len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9') {
		return sailSyncRepresentation{}, bad
	}
	return v, nil
}
func compareSyncRepresentation(previous, current sailSyncRepresentation) error {
	if previous != current {
		return errors.New("Server representation changed; synchronization needs review")
	}
	return nil
}
