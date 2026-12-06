package main

// Hover-card thumbnails for the player's Previous/Next arrows. A frame is captured only when the sibling
// video is fully downloaded; anything else keeps the skin's neutral placeholder. Capture uses the mpv Sail
// already ships (headless --vo=image), so no other tool is needed.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
)

// thumbW is the capture width; the skin resamples to the card's on-screen size when the card opens.
const thumbW = 560

// mpvThumbBin is the player binary used for frame captures; tests replace it.
var mpvThumbBin = mpvPath

// mpvThumbBin is the player binary used for frame captures; tests replace it.
func mpvCaptureThumb(video, playerDir string) (path string, w, h int, err error) {
	return mpvCaptureThumbAt(video, playerDir, "15%")
}

// mpvCaptureThumbAt captures one frame at the given position (mpv --start syntax). The hover cards take
// theirs near the start; the loading art takes its last-resort frame from the middle of the file.
func mpvCaptureThumbAt(video, playerDir, start string) (path string, w, h int, err error) {
	tmp, err := os.MkdirTemp("", "sail-thumb")
	if err != nil {
		return "", 0, 0, err
	}
	defer os.RemoveAll(tmp)
	cmd := exec.Command(mpvThumbBin(), "--no-config", "--vo=image", "--vo-image-format=png",
		"--vo-image-out-dir="+tmp, "--frames=1", "--start="+start, "--aid=no", "--sid=no",
		"--vf-add=scale="+fmt.Sprint(thumbW)+":-2", video)
	quietProcess(cmd)
	if err = cmd.Run(); err != nil {
		return "", 0, 0, fmt.Errorf("frame capture failed: %v", err)
	}
	entries, _ := os.ReadDir(tmp)
	var pngPath string
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".png" {
			pngPath = filepath.Join(tmp, e.Name())
			break
		}
	}
	if pngPath == "" {
		return "", 0, 0, fmt.Errorf("frame capture wrote nothing")
	}
	w, h, err = pngToBGRA(pngPath, filepath.Join(playerDir, "sail-thumb-"+filepath.Base(video)+".bgra"))
	if err != nil {
		return "", 0, 0, err
	}
	if err = writeThumbMeta(playerDir, video, w, h); err != nil {
		return "", 0, 0, err
	}
	return filepath.Join(playerDir, "sail-thumb-"+filepath.Base(video)+".bgra"), w, h, nil
}

// pngToBGRA decodes a captured PNG frame into the raw BGRA pixels mpv's overlay reads, and returns the size.
func pngToBGRA(pngPath, out string) (w, h int, err error) {
	f, err := os.Open(pngPath)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return 0, 0, err
	}
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	var buf bytes.Buffer
	buf.Grow(w * h * 4)
	px := make([]byte, 4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			px[0], px[1], px[2], px[3] = byte(bl>>8), byte(g>>8), byte(r>>8), 0xFF
			buf.Write(px)
		}
	}
	if err = os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
		return 0, 0, err
	}
	return w, h, nil
}

// bgraHeader is a small JSON sidecar so the skin knows the pixel size of a thumbnail file.
func writeThumbMeta(playerDir, video string, w, h int) error {
	m := map[string]int{"w": w, "h": h}
	b, _ := json.Marshal(m)
	return os.WriteFile(filepath.Join(playerDir, "sail-thumb-"+filepath.Base(video)+".json"), b, 0o600)
}
