package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseHFRepo(t *testing.T) {
	cases := []struct{ in, kind, id, rev string }{
		{"org/model", "models", "org/model", "main"},
		{"https://huggingface.co/org/model", "models", "org/model", "main"},
		{"https://huggingface.co/org/model/tree/v2/sub", "models", "org/model", "v2"},
		{"https://huggingface.co/datasets/org/ds", "datasets", "org/ds", "main"},
	}
	for _, c := range cases {
		r, e := parseHFRepo(c.in)
		if e != nil || r.Kind != c.kind || r.ID != c.id || r.Rev != c.rev {
			t.Errorf("%s: %+v %v", c.in, r, e)
		}
	}
	for _, bad := range []string{"", "one", "https://evil.example/org/model", "http://huggingface.co/org/model", "org/../x", "https://u:p@huggingface.co/a/b", "org/mod el"} {
		if _, e := parseHFRepo(bad); e == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestParseHFTree(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	body := []byte(`[{"type":"directory","path":"sub"},{"type":"file","path":"sub/w.bin","size":5,"lfs":{"oid":"` + sha + `"}},{"type":"file","path":"config.json","size":2},{"type":"file","path":"../evil","size":1}]`)
	r := hfRepo{Kind: "models", ID: "org/model", Rev: "main"}
	files, e := parseHFTree(r, body)
	if e != nil || len(files) != 2 {
		t.Fatal(files, e)
	}
	if files[0].Path != "config.json" || files[0].SHA256 != "" || files[1].SHA256 != sha {
		t.Fatalf("%+v", files)
	}
	if files[1].URL != "https://huggingface.co/org/model/resolve/main/sub/w.bin" {
		t.Fatal(files[1].URL)
	}
}

func TestExpectedHashVerdict(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "f.bin")
	os.WriteFile(p, []byte("data"), 0o600)
	sum := sha256.Sum256([]byte("data"))
	good := hex.EncodeToString(sum[:])
	j1 := &Job{ID: "h1", Name: "f.bin", Status: "complete"}
	j2 := &Job{ID: "h2", Name: "f.bin", Status: "complete"}
	a.state.Jobs = append(a.state.Jobs, j1, j2)
	a.verifyExpectedHash("h1", p, good)
	a.verifyExpectedHash("h2", p, "00"+good[2:])
	a.mu.Lock()
	defer a.mu.Unlock()
	_ = time.Now
	if j1.HashVerdict != "match" || j2.HashVerdict != "mismatch" {
		t.Fatal(j1.HashVerdict, j2.HashVerdict)
	}
}
