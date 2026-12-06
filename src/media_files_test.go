package main

import (
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// metaImageBGRA turns a cached JPEG or PNG into the raw BGRA + sidecar the player skin reads.
func TestMetaImageBGRA(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string, enc func(string, image.Image)) string {
		img := image.NewRGBA(image.Rect(0, 0, 12, 9))
		for y := 0; y < 9; y++ {
			for x := 0; x < 12; x++ {
				img.Set(x, y, color.RGBA{uint8(20 * x), uint8(20 * y), 250, 255})
			}
		}
		enc(filepath.Join(dir, name), img)
		return filepath.Join(dir, name)
	}
	pngFile := mk("a", func(p string, img image.Image) {
		f, _ := os.Create(p)
		defer f.Close()
		png.Encode(f, img)
	})
	jpgFile := mk("b", func(p string, img image.Image) {
		f, _ := os.Create(p)
		defer f.Close()
		jpeg.Encode(f, img, nil)
	})
	for _, src := range []string{pngFile, jpgFile} {
		out, err := metaImageBGRA(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		var meta struct {
			W int `json:"w"`
			H int `json:"h"`
		}
		b, _ := os.ReadFile(src + ".json")
		if json.Unmarshal(b, &meta) != nil || meta.W != 12 || meta.H != 9 {
			t.Fatalf("%s: sidecar %s", src, b)
		}
		px, _ := os.ReadFile(out)
		if len(px) != 12*9*4 {
			t.Fatalf("%s: %d bytes", src, len(px))
		}
		// pixel (0,0) is r=0,g=0,b=250 -> BGRA 250,0,0,255 (JPEG rounds within its lossy tolerance)
		if px[0] < 200 || px[1] > 40 || px[2] > 40 || px[3] != 0xFF {
			t.Fatalf("%s: first pixel %v", src, px[:4])
		}
		// second call serves the cached conversion
		if again, err := metaImageBGRA(src); err != nil || again != out {
			t.Fatalf("%s: cached %v %s", src, err, again)
		}
	}
}
