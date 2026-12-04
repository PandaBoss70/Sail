//go:build darwin

package main

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

// The font list is read at most once per macFontsTTL; the fonts endpoint asks for it on every request.
const macFontsTTL = 5 * time.Minute

var (
	macFontsMu   sync.Mutex
	macFontsList []string
	macFontsAt   time.Time
	macFontsRead = func() []string { // a test replaces it
		dirs := []string{"/System/Library/Fonts", "/Library/Fonts"}
		if home, e := os.UserHomeDir(); e == nil {
			dirs = append(dirs, filepath.Join(home, "Library", "Fonts"))
		}
		return macFontFamilies(dirs)
	}
)

func macInstalledFonts() []string {
	macFontsMu.Lock()
	defer macFontsMu.Unlock()
	if macFontsList == nil || time.Since(macFontsAt) >= macFontsTTL {
		macFontsList, macFontsAt = macFontsRead(), time.Now()
	}
	return macFontsList
}

func init() { installedFonts = macInstalledFonts }

// macFontFamilies lists the family names of the .ttf, .ttc and .otf files in dirs (and one level of folders below
// them, such as /System/Library/Fonts/Supplemental). With none readable it gives the fallback list. Arial is always in.
func macFontFamilies(dirs []string) []string {
	var names []string
	files := 0
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		ents, e := os.ReadDir(dir)
		if e != nil {
			return
		}
		for _, d := range ents {
			if files >= 3000 || strings.HasPrefix(d.Name(), ".") {
				continue
			}
			p := filepath.Join(dir, d.Name())
			if d.IsDir() {
				if depth < 1 {
					walk(p, depth+1)
				}
				continue
			}
			switch strings.ToLower(filepath.Ext(d.Name())) {
			case ".ttf", ".ttc", ".otf":
				files++
				names = append(names, fontFileFamilies(p)...)
			}
		}
	}
	for _, d := range dirs {
		walk(d, 0)
	}
	var out []string
	for _, n := range names {
		if !strings.HasPrefix(n, ".") { // system-only faces such as ".SF NS"
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return withArial(fallbackFonts)
	}
	return withArial(out)
}

// fontFileFamilies reads the family names from a TrueType/OpenType file or collection. It reads only the headers and
// the name tables.
func fontFileFamilies(path string) []string {
	f, e := os.Open(path)
	if e != nil {
		return nil
	}
	defer f.Close()
	hdr := make([]byte, 12)
	if _, e := f.ReadAt(hdr, 0); e != nil {
		return nil
	}
	offsets := []int64{0}
	if string(hdr[:4]) == "ttcf" {
		n := binary.BigEndian.Uint32(hdr[8:12])
		if n == 0 || n > 64 {
			return nil
		}
		b := make([]byte, 4*n)
		if _, e := f.ReadAt(b, 12); e != nil {
			return nil
		}
		offsets = offsets[:0]
		for i := uint32(0); i < n; i++ {
			offsets = append(offsets, int64(binary.BigEndian.Uint32(b[4*i:])))
		}
	}
	var out []string
	for _, o := range offsets {
		if n := sfntFamily(f, o); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// sfntFamily gives the typographic family name (name ID 16) of the font at offset o, or else its family name (ID 1).
func sfntFamily(r io.ReaderAt, o int64) string {
	h := make([]byte, 12)
	if _, e := r.ReadAt(h, o); e != nil {
		return ""
	}
	numTables := int(binary.BigEndian.Uint16(h[4:6]))
	if numTables == 0 || numTables > 512 {
		return ""
	}
	recs := make([]byte, 16*numTables)
	if _, e := r.ReadAt(recs, o+12); e != nil {
		return ""
	}
	var nameOff, nameLen uint32
	for i := 0; i < numTables; i++ {
		rec := recs[16*i:]
		if string(rec[:4]) == "name" {
			nameOff, nameLen = binary.BigEndian.Uint32(rec[8:12]), binary.BigEndian.Uint32(rec[12:16])
			break
		}
	}
	if nameLen < 6 || nameLen > 1<<20 {
		return ""
	}
	t := make([]byte, nameLen)
	if _, e := r.ReadAt(t, int64(nameOff)); e != nil {
		return ""
	}
	count, strOff := int(binary.BigEndian.Uint16(t[2:4])), int(binary.BigEndian.Uint16(t[4:6]))
	if 6+12*count > len(t) {
		return ""
	}
	// best[nameID] is the best string found so far and its rank (lower is better).
	type pick struct {
		s    string
		rank int
	}
	best := map[uint16]pick{}
	for i := 0; i < count; i++ {
		rec := t[6+12*i:]
		plat, enc, lang, id := binary.BigEndian.Uint16(rec[0:2]), binary.BigEndian.Uint16(rec[2:4]), binary.BigEndian.Uint16(rec[4:6]), binary.BigEndian.Uint16(rec[6:8])
		ln, off := int(binary.BigEndian.Uint16(rec[8:10])), int(binary.BigEndian.Uint16(rec[10:12]))
		if id != 1 && id != 16 {
			continue
		}
		start := strOff + off
		if start+ln > len(t) || ln == 0 {
			continue
		}
		raw := t[start : start+ln]
		var s string
		rank := 9
		switch {
		case plat == 3 && (enc == 1 || enc == 10) || plat == 0:
			if ln%2 != 0 {
				continue
			}
			u := make([]uint16, ln/2)
			for j := range u {
				u[j] = binary.BigEndian.Uint16(raw[2*j:])
			}
			s = string(utf16.Decode(u))
			rank = 3
			if plat == 3 && lang == 0x409 {
				rank = 0
			} else if plat == 0 {
				rank = 1
			}
		case plat == 1 && enc == 0 && lang == 0:
			ascii := true
			for _, c := range raw {
				if c < 0x20 || c > 0x7e {
					ascii = false
				}
			}
			if !ascii {
				continue
			}
			s, rank = string(raw), 2
		default:
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if p, ok := best[id]; !ok || rank < p.rank {
			best[id] = pick{s, rank}
		}
	}
	if p, ok := best[16]; ok {
		return p.s
	}
	return best[1].s
}
