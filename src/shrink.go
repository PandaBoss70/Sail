package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Make smaller: fit a finished file under a size limit with FFmpeg. Part of the opt-in file conversion setting. The
// original is never changed; the result is written beside it as "name (small).ext". A limit that cannot be met sensibly
// is refused before anything runs.
const shrinkSafety = 0.95

type shrinkPlan struct {
	Kind      string // video, audio, image
	VideoKbps int
	AudioKbps int
	Height    int
	FPS30     bool
}

var errShrinkTooSmall = errors.New("That size limit is too small for this file. Choose a larger limit")

func mediaKind(ext string) string {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "mp4", "m4v", "mkv", "webm", "mov", "avi", "wmv", "flv", "ts", "mpg", "mpeg", "3gp":
		return "video"
	case "mp3", "m4a", "wav", "flac", "ogg", "oga", "opus", "aac", "wma":
		return "audio"
	case "jpg", "jpeg", "png", "webp", "bmp", "gif", "tif", "tiff":
		return "image"
	}
	return ""
}

// planShrink decides the bitrates and resolution from the limit and the length. Pure, so it can be tested.
func planShrink(kind string, durationSec float64, limitBytes int64) (shrinkPlan, error) {
	if limitBytes < 50*1024 {
		return shrinkPlan{}, errShrinkTooSmall
	}
	switch kind {
	case "image":
		return shrinkPlan{Kind: kind}, nil
	case "audio", "video":
		if durationSec < 0.5 {
			return shrinkPlan{}, errors.New("The length of the file could not be read")
		}
		totalKbps := float64(limitBytes) * 8 * shrinkSafety / durationSec / 1000
		if kind == "audio" {
			if totalKbps < 32 {
				return shrinkPlan{}, errShrinkTooSmall
			}
			if totalKbps > 320 {
				totalKbps = 320
			}
			return shrinkPlan{Kind: kind, AudioKbps: int(totalKbps)}, nil
		}
		audio := 128
		if totalKbps < 600 {
			audio = 64
		} else if totalKbps < 1500 {
			audio = 96
		}
		video := int(totalKbps) - audio
		if video < 150 {
			return shrinkPlan{}, errShrinkTooSmall
		}
		h := 360
		switch {
		case video >= 2500:
			h = 1080
		case video >= 1200:
			h = 720
		case video >= 600:
			h = 480
		}
		return shrinkPlan{Kind: kind, VideoKbps: video, AudioKbps: audio, Height: h, FPS30: video < 1500}, nil
	}
	return shrinkPlan{}, errors.New("This kind of file cannot be made smaller")
}

func shrinkVideoArgs(p shrinkPlan, in, out string, pass int, logbase string) []string {
	vf := "scale=-2:'min(" + strconv.Itoa(p.Height) + ",ih)'"
	if p.FPS30 {
		vf += ",fps=30"
	}
	a := []string{"-hide_banner", "-nostdin", "-y", "-i", in, "-vf", vf, "-c:v", "libx264", "-preset", "medium", "-b:v", strconv.Itoa(p.VideoKbps) + "k", "-pix_fmt", "yuv420p", "-pass", strconv.Itoa(pass), "-passlogfile", logbase}
	if pass == 1 {
		return append(a, "-an", "-f", "null", os.DevNull)
	}
	return append(a, "-c:a", "aac", "-b:a", strconv.Itoa(p.AudioKbps)+"k", "-movflags", "+faststart", out)
}

func shrinkAudioArgs(p shrinkPlan, in, out string) []string {
	codec := "libmp3lame"
	if strings.EqualFold(filepath.Ext(out), ".m4a") {
		codec = "aac"
	}
	return []string{"-hide_banner", "-nostdin", "-y", "-i", in, "-vn", "-c:a", codec, "-b:a", strconv.Itoa(p.AudioKbps) + "k", out}
}

func shrinkImageArgs(in, out string, quality, maxSide int) []string {
	a := []string{"-hide_banner", "-nostdin", "-y", "-i", in}
	if maxSide > 0 {
		a = append(a, "-vf", fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", maxSide, maxSide))
	}
	return append(a, "-frames:v", "1", "-q:v", strconv.Itoa(quality), out)
}

func ffprobeBinary(dir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, "ffprobe.exe")
	}
	return filepath.Join(dir, "ffprobe")
}

func probeDuration(ctx context.Context, ffprobe, in string) float64 {
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", in)
	configureVideoProcess(cmd)
	out, e := cmd.Output()
	if e != nil {
		return 0
	}
	d, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return d
}

func (a *App) startShrink(id string, limitMB int) error {
	if !a.state.ConvertEnabled {
		return errors.New("File conversion is turned off in Settings")
	}
	if limitMB < 1 || limitMB > 100000 {
		return errors.New("Enter a size limit in MB")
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
		kind := mediaKind(filepath.Ext(p))
		if kind == "" {
			return errors.New("This kind of file cannot be made smaller")
		}
		if st, e := os.Stat(p); e != nil || st.Size() <= int64(limitMB)*1024*1024 {
			return errors.New("The file is already under that size")
		}
		j.ConvertResult = "running"
		go a.runShrink(id, p, kind, int64(limitMB)*1024*1024)
		return nil
	}
	return errors.New("download not found")
}

func (a *App) runShrink(id, src, kind string, limit int64) {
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
		sailLogC("SHRINK", "shrink: tools could not be verified: %v", e)
		return
	}
	defer rt.release()
	ffmpeg, ffprobe := ffmpegBinary(rt.FFmpeg), ffprobeBinary(rt.FFmpeg)
	if _, e := os.Stat(ffmpeg); e != nil {
		result = "missing"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), convertTimeout)
	defer cancel()
	dur := 0.0
	if kind != "image" {
		dur = probeDuration(ctx, ffprobe, src)
	}
	plan, e := planShrink(kind, dur, limit)
	if e != nil {
		result = "toosmall"
		sailLogC("SHRINK", "shrink: %v", e)
		return
	}
	dir := filepath.Dir(src)
	ext := filepath.Ext(src)
	outExt := ext
	if kind == "video" {
		outExt = ".mp4"
	}
	if kind == "audio" && !strings.EqualFold(ext, ".m4a") {
		outExt = ".mp3"
	}
	if kind == "image" && !strings.EqualFold(ext, ".webp") {
		outExt = ".jpg"
	}
	base := strings.TrimSuffix(filepath.Base(src), ext) + " (small)"
	tmp := filepath.Join(dir, ".sail-shrink-"+randomID(8)+outExt)
	logbase := filepath.Join(dir, ".sail-pass-"+randomID(8))
	cleanup := func() {
		os.Remove(tmp)
		m, _ := filepath.Glob(logbase + "*")
		for _, f := range m {
			os.Remove(f)
		}
	}
	defer cleanup()
	run := func(args []string) error {
		cmd := exec.CommandContext(ctx, ffmpeg, args...)
		configureVideoProcess(cmd)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if e := cmd.Run(); e != nil {
			t := stderr.String()
			if len(t) > 400 {
				t = t[len(t)-400:]
			}
			sailLogC("SHRINK", "shrink failed: %v %s", e, t)
			return e
		}
		return nil
	}
	fits := func() bool {
		st, e := os.Stat(tmp)
		return e == nil && st.Size() > 0 && st.Size() <= limit
	}
	sailLogC("SHRINK", "shrink: %s under %d bytes (%s)", filepath.Base(src), limit, kind)
	for attempt := 0; attempt < 2 && !fits(); attempt++ {
		os.Remove(tmp)
		switch kind {
		case "video":
			if e := run(shrinkVideoArgs(plan, src, tmp, 1, logbase)); e != nil {
				return
			}
			if e := run(shrinkVideoArgs(plan, src, tmp, 2, logbase)); e != nil {
				return
			}
			if !fits() {
				plan.VideoKbps = plan.VideoKbps * 85 / 100
				if plan.VideoKbps < 150 {
					result = "toosmall"
					return
				}
			}
		case "audio":
			if e := run(shrinkAudioArgs(plan, src, tmp)); e != nil {
				return
			}
			if !fits() {
				plan.AudioKbps = plan.AudioKbps * 85 / 100
				if plan.AudioKbps < 32 {
					result = "toosmall"
					return
				}
			}
		case "image":
			for _, step := range []struct{ q, side int }{{4, 0}, {8, 0}, {14, 0}, {20, 0}, {24, 2560}, {28, 1920}, {31, 1280}, {31, 800}} {
				os.Remove(tmp)
				if e := run(shrinkImageArgs(src, tmp, step.q, step.side)); e != nil {
					return
				}
				if fits() {
					break
				}
			}
			attempt = 1
		}
	}
	if !fits() {
		result = "toosmall"
		sailLogC("SHRINK", "shrink: the result is still over the limit; nothing was kept")
		return
	}
	for tries := 0; tries < 5; tries++ {
		final := freeConvertName(dir, base, strings.TrimPrefix(outExt, "."))
		if linkPathNoReplace(tmp, filepath.Join(dir, final)) == nil {
			result, name = "done", final
			sailLogC("SHRINK", "shrink: finished %s", final)
			return
		}
	}
}
