package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// File conversion with FFmpeg: an opt-in setting, off by default. The finished file is never changed or removed. The
// result is written next to it under the same name with the new extension (a number is added when that name is taken).
const convertTimeout = 2 * time.Hour

var convertTargets = []string{"mp3", "m4a", "wav", "flac", "ogg", "mp4", "webm", "jpg", "png", "webp", "gif"}

func validConvertTarget(t string) bool {
	for _, x := range convertTargets {
		if x == t {
			return true
		}
	}
	return false
}

func convertArgs(target, in, out string) []string {
	a := []string{"-hide_banner", "-nostdin", "-y", "-i", in}
	switch target {
	case "mp3":
		a = append(a, "-vn", "-c:a", "libmp3lame", "-q:a", "2")
	case "m4a":
		a = append(a, "-vn", "-c:a", "aac", "-b:a", "192k")
	case "wav":
		a = append(a, "-vn", "-c:a", "pcm_s16le")
	case "flac":
		a = append(a, "-vn", "-c:a", "flac")
	case "ogg":
		a = append(a, "-vn", "-c:a", "libvorbis", "-q:a", "5")
	case "mp4":
		a = append(a, "-c:v", "libx264", "-preset", "medium", "-crf", "23", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart")
	case "webm":
		a = append(a, "-c:v", "libvpx-vp9", "-crf", "32", "-b:v", "0", "-c:a", "libopus")
	case "jpg":
		a = append(a, "-frames:v", "1", "-q:v", "2")
	case "png":
		a = append(a, "-frames:v", "1")
	case "webp":
		a = append(a, "-frames:v", "1", "-quality", "85")
	case "gif":
		a = append(a, "-vf", "fps=12,scale=480:-1:flags=lanczos", "-loop", "0")
	}
	return append(a, out)
}

func ffmpegBinary(dir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, "ffmpeg.exe")
	}
	return filepath.Join(dir, "ffmpeg")
}

// freeConvertName picks base.ext, then base (2).ext and so on, never an existing file.
func freeConvertName(dir, base, ext string) string {
	for n := 1; n < 1000; n++ {
		name := base + "." + ext
		if n > 1 {
			name = base + " (" + itoa(n) + ")." + ext
		}
		if _, e := os.Lstat(filepath.Join(dir, name)); os.IsNotExist(e) {
			return name
		}
	}
	return base + "-" + randomID(4) + "." + ext
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

func (a *App) startConvert(id, target string) error {
	if !a.state.ConvertEnabled {
		return errors.New("File conversion is turned off in Settings")
	}
	if !validConvertTarget(target) {
		return errors.New("Choose a format from the list")
	}
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if j.ConvertResult == "running" {
			return errors.New("A conversion of this file is already running")
		}
		p, e := a.completedPath(j)
		if e != nil {
			return e
		}
		if strings.EqualFold(strings.TrimPrefix(filepath.Ext(p), "."), target) {
			return errors.New("The file is already in that format")
		}
		j.ConvertResult = "running"
		safeGo("a conversion", func() { a.runConvert(id, p, target) })
		return nil
	}
	return errors.New("download not found")
}

func (a *App) runConvert(id, src, target string) {
	result, name := "failed", ""
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, j := range a.state.Jobs {
			if j.ID == id {
				j.ConvertResult, j.ConvertName = result, name
			}
		}
		a.save()
	}()
	rt, e := a.videoToolRuntime()
	if e != nil {
		sailLogC("CONVERT", "convert: tools could not be verified: %v", e)
		return
	}
	defer rt.release()
	bin := ffmpegBinary(rt.FFmpeg)
	if _, e := os.Stat(bin); e != nil {
		result = "missing"
		sailLogC("CONVERT", "convert: FFmpeg is not installed")
		return
	}
	dir := filepath.Dir(src)
	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	tmp := filepath.Join(dir, ".sail-convert-"+randomID(8)+"."+target)
	ctx, cancel := context.WithTimeout(context.Background(), convertTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, convertArgs(target, src, tmp)...)
	configureVideoProcess(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	sailLogC("CONVERT", "convert: %s to %s", filepath.Base(src), target)
	if e := cmd.Run(); e != nil {
		os.Remove(tmp)
		tail := stderr.String()
		if len(tail) > 400 {
			tail = tail[len(tail)-400:]
		}
		sailLogC("CONVERT", "convert failed: %v %s", e, tail)
		return
	}
	for tries := 0; tries < 5; tries++ {
		final := freeConvertName(dir, base, target)
		if e := os.Link(tmp, filepath.Join(dir, final)); e == nil {
			os.Remove(tmp)
			result, name = "done", final
			sailLogC("CONVERT", "convert: finished %s", final)
			return
		}
	}
	os.Remove(tmp)
	sailLogC("CONVERT", "convert: the result could not be placed next to the file")
}

func (a *App) saveConvertSettings(on bool) error {
	old := a.state.ConvertEnabled
	a.state.ConvertEnabled = on
	if e := a.save(); e != nil {
		a.state.ConvertEnabled = old
		return e
	}
	return nil
}
