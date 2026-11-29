package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func adoptFixture(t *testing.T) (ResumeAdoptionRecord, string, string, []byte) {
	dir := t.TempDir()
	data := bytes.Repeat([]byte("sail-prefix-"), 50)
	src := filepath.Join(dir, "owner.bin")
	if e := os.WriteFile(src, append(append([]byte{}, data...), []byte("extra tail")...), 0o600); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(data)
	return ResumeAdoptionRecord{"j1", "https://example.test/a", `"v1"`, 1000, int64(len(data)), hex.EncodeToString(sum[:])}, src, t.TempDir(), data
}
func TestAdoptStagesExactPrefixAndLeavesOriginalAlone(t *testing.T) {
	rec, src, stage, data := adoptFixture(t)
	before, _ := os.ReadFile(src)
	p, e := stageAdoptedPrefix(rec, "j1", rec.URL, src, stage)
	if e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(p.Path)
	after, _ := os.ReadFile(src)
	if !bytes.Equal(got, data) || !bytes.Equal(before, after) || filepath.Dir(p.Path) != stage {
		t.Fatal("staged copy or original wrong")
	}
}
func TestAdoptRefusesWithoutProvenanceOrOnMismatch(t *testing.T) {
	rec, src, stage, _ := adoptFixture(t)
	for name, c := range map[string]func() (ResumeAdoptionRecord, string, string){
		"no record": func() (ResumeAdoptionRecord, string, string) { return ResumeAdoptionRecord{}, "j1", rec.URL },
		"other job": func() (ResumeAdoptionRecord, string, string) { return rec, "j2", rec.URL },
		"other url": func() (ResumeAdoptionRecord, string, string) { return rec, "j1", "https://example.test/b" },
		"bad hash": func() (ResumeAdoptionRecord, string, string) {
			r := rec
			r.PrefixSHA = bytes.NewBufferString("").String() + hex.EncodeToString(make([]byte, 32))
			return r, "j1", rec.URL
		},
		"too long": func() (ResumeAdoptionRecord, string, string) { r := rec; r.Bytes = 1 << 20; return r, "j1", rec.URL },
	} {
		r, j, u := c()
		if p, e := stageAdoptedPrefix(r, j, u, src, stage); e == nil || p != nil {
			t.Fatal(name, "accepted")
		}
	}
	// A failed stage empties its own file through the handle and keeps the name; nothing is removed by path.
	m, _ := filepath.Glob(filepath.Join(stage, "*"))
	for _, f := range m {
		if st, e := os.Stat(f); e != nil || st.Size() != 0 {
			t.Fatal("staged leftover with bytes", f)
		}
	}
}
func TestAdoptedRangeAcceptance(t *testing.T) {
	rec, _, stage, _ := adoptFixture(t)
	n := rec.Bytes
	cr := "bytes 600-999/1000"
	if !adoptedRangeAccepted(rec, 206, `"v1"`, "", cr, 1000-n) || !adoptedRangeAccepted(rec, 206, `"v1"`, "Identity", cr, 1000-n) {
		t.Fatal("good range refused")
	}
	bad := map[string]bool{
		"200":       adoptedRangeAccepted(rec, 200, `"v1"`, "", cr, 1000-n),
		"validator": adoptedRangeAccepted(rec, 206, `"v2"`, "", cr, 1000-n),
		"weak":      adoptedRangeAccepted(ResumeAdoptionRecord{rec.JobID, rec.URL, `W/"v1"`, rec.Total, rec.Bytes, rec.PrefixSHA}, 206, `W/"v1"`, "", cr, 1000-n),
		"empty val": adoptedRangeAccepted(rec, 206, "", "", cr, 1000-n),
		"gzip":      adoptedRangeAccepted(rec, 206, `"v1"`, "gzip", cr, 1000-n),
		"offset":    adoptedRangeAccepted(rec, 206, `"v1"`, "", "bytes 0-999/1000", 1000),
		"garbage":   adoptedRangeAccepted(rec, 206, `"v1"`, "", "bytes x", 1000-n),
		"trailing":  adoptedRangeAccepted(rec, 206, `"v1"`, "", cr+"x", 1000-n),
		"plus":      adoptedRangeAccepted(rec, 206, `"v1"`, "", "bytes 600-+999/1000", 1000-n),
		"total":     adoptedRangeAccepted(rec, 206, `"v1"`, "", "bytes 600-999/900", 1000-n),
		"star":      adoptedRangeAccepted(rec, 206, `"v1"`, "", "bytes 600-999/*", 1000-n),
		"short end": adoptedRangeAccepted(rec, 206, `"v1"`, "", "bytes 600-900/1000", 301),
		"length":    adoptedRangeAccepted(rec, 206, `"v1"`, "", cr, 5),
	}
	for name, ok := range bad {
		if ok {
			t.Fatal(name, "accepted")
		}
	}
	if _, e := stageAdoptedPrefix(ResumeAdoptionRecord{rec.JobID, rec.URL, `W/"v1"`, rec.Total, rec.Bytes, rec.PrefixSHA}, rec.JobID, rec.URL, "/nonexistent", stage); e == nil {
		t.Fatal("weak validator record adopted")
	}
	p, e := adoptedResumeFallbackName(stage)
	if e != nil || filepath.Dir(p.Path) != stage {
		t.Fatal(e)
	}
}

func TestAppendAdoptedBodyExactCounts(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		ok   bool
	}{"exact": {strings.Repeat("x", 400), true}, "short": {strings.Repeat("x", 399), false}, "long": {strings.Repeat("x", 401), false}, "empty": {"", false}} {
		rec, src, stage, data := adoptFixture(t)
		p, e := stageAdoptedPrefix(rec, "j1", rec.URL, src, stage)
		if e != nil {
			t.Fatal(e)
		}
		e = appendAdoptedBody(rec, p, strings.NewReader(c.body))
		got, _ := os.ReadFile(p.Path)
		if c.ok {
			if e != nil || int64(len(got)) != rec.Total || !bytes.HasPrefix(got, data) || p.Abandoned {
				t.Fatal(name, e)
			}
			p.Close()
		} else if e == nil || !p.Abandoned || !p.Emptied || p.AbandonErr != nil || len(got) != 0 {
			t.Fatal(name, "accepted or bytes kept", e, len(got))
		}
		if orig, _ := os.ReadFile(src); !bytes.HasPrefix(orig, data) || len(orig) != len(data)+len("extra tail") {
			t.Fatal(name, "owner file changed")
		}
	}
	if e := appendAdoptedBody(ResumeAdoptionRecord{}, &stagedAdoption{}, strings.NewReader("")); e == nil {
		t.Fatal("no handle accepted")
	}
}

// Writes go through the handle Sail created and cleanup never deletes by path, so a file or symlink swapped into the
// staged name is never written to, truncated or removed.
func TestAdoptSwappedPathNeverTouched(t *testing.T) {
	for _, mode := range []string{"regular", "symlink"} {
		for _, body := range []string{strings.Repeat("x", 400), "short"} {
			rec, src, stage, _ := adoptFixture(t)
			p, e := stageAdoptedPrefix(rec, "j1", rec.URL, src, stage)
			if e != nil {
				t.Fatal(e)
			}
			foreign := filepath.Join(t.TempDir(), "foreign.bin")
			content := []byte(strings.Repeat("F", int(rec.Bytes)))
			os.WriteFile(foreign, content, 0o600)
			os.Remove(p.Path)
			if mode == "regular" {
				os.WriteFile(p.Path, content, 0o600)
			} else if e := os.Symlink(foreign, p.Path); e != nil {
				t.Skip("symlinks unavailable")
			}
			appendAdoptedBody(rec, p, strings.NewReader(body))
			if got, _ := os.ReadFile(foreign); !bytes.Equal(got, content) {
				t.Fatal(mode, len(body), "foreign file changed")
			}
			if _, e := os.Lstat(p.Path); e != nil {
				t.Fatal(mode, len(body), "foreign name removed")
			}
			p.Close()
		}
	}
}
