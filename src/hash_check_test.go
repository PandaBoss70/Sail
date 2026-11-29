package main

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckFileHash(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.bin")
	data := []byte("hello sail")
	if e := os.WriteFile(p, data, 0o600); e != nil {
		t.Fatal(e)
	}
	s := sha256.Sum256(data)
	m := md5.Sum(data)
	sh, mh := hex.EncodeToString(s[:]), hex.EncodeToString(m[:])
	r, e := checkFileHash(p, "")
	if e != nil || r.Checked || r.Actual != sh || r.Algorithm != "SHA-256" || r.Size != int64(len(data)) {
		t.Fatalf("plain: %+v %v", r, e)
	}
	r, e = checkFileHash(p, strings.ToUpper(sh)+"  f.bin")
	if e != nil || !r.Checked || !r.Match {
		t.Fatalf("sha256 match: %+v %v", r, e)
	}
	r, e = checkFileHash(p, mh)
	if e != nil || !r.Match || r.Algorithm != "MD5" {
		t.Fatalf("md5 match: %+v %v", r, e)
	}
	bad := "0" + sh[1:]
	if sh[0] == '0' {
		bad = "1" + sh[1:]
	}
	r, e = checkFileHash(p, bad)
	if e != nil || !r.Checked || r.Match {
		t.Fatalf("mismatch must not match: %+v %v", r, e)
	}
	for _, v := range []string{"abc", "zz" + sh[2:], sh + "00"} {
		if _, e := checkFileHash(p, v); e == nil {
			t.Fatalf("%q must be refused", v)
		}
	}
	if _, e := checkFileHash(filepath.Join(t.TempDir(), "missing"), ""); e == nil {
		t.Fatal("missing file must fail")
	}
	b, _ := os.ReadFile(p)
	if string(b) != string(data) {
		t.Fatal("file changed")
	}
}
