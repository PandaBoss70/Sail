package main

import (
	"bytes"
	"image/png"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// The status window cannot show raw pixels, so the captured frame is served as a PNG. This drives the real
// route with a real frame file and checks the bytes decode back to the right size.
func TestServeMetaFrameEncodesPNG(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	old := mpvPlayerDir
	mpvPlayerDir = func() string { return dir }
	defer func() { mpvPlayerDir = old }()
	hash := "0123456789abcdef0123456789abcdef01234567"
	w, h := 8, 8
	pix := make([]byte, w*h*4)
	for i := range pix {
		pix[i] = byte(i)
	}
	raw := thumbCachePath(dir, hash, 0)
	if err := os.WriteFile(raw, pix, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strings.TrimSuffix(raw, ".bgra")+".json", []byte(`{"w":8,"h":8}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	a.serveMetaFrame(rec, httptest.NewRequest("GET", "/meta-frame?hash="+hash, nil))
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("content type %q", ct)
	}
	img, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("the body is not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != w || b.Dy() != h {
		t.Fatalf("frame size %dx%d, want %dx%d", b.Dx(), b.Dy(), w, h)
	}
	// A hash that is not a hash never reaches the disk.
	rec = httptest.NewRecorder()
	a.serveMetaFrame(rec, httptest.NewRequest("GET", "/meta-frame?hash=../../etc/passwd", nil))
	if rec.Code != 400 {
		t.Fatalf("bad hash must be refused, got %d", rec.Code)
	}
	// A torrent with no captured frame answers 404 rather than a broken image.
	rec = httptest.NewRecorder()
	a.serveMetaFrame(rec, httptest.NewRequest("GET", "/meta-frame?hash="+strings.Repeat("a", 40), nil))
	if rec.Code != 404 {
		t.Fatalf("missing frame must be 404, got %d", rec.Code)
	}
}
