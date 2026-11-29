package main

import (
	"path/filepath"
	"runtime"
)

type VideoToolRuntime struct {
	YT, Deno, FFmpeg, M3U8 string
	release                func()
}

func (a *App) videoToolRuntime() (*VideoToolRuntime, error) {
	rt := &VideoToolRuntime{YT: ytBinary(), Deno: toolPath("deno.exe"), FFmpeg: toolPath("."), M3U8: streamBinary(), release: func() {}}
	if runtime.GOOS != "windows" {
		return rt, nil
	}
	reg, e := a.managedToolRegistry()
	if e != nil {
		return nil, e
	}
	selection, release, e := reg.acquireVerified()
	if e != nil {
		return nil, e
	}
	rt.release = release
	root := reg.root
	if id := selection["yt-dlp"]; id != "" {
		rt.YT = filepath.Join(root, "packages", "yt-dlp", id, "yt-dlp.exe")
	}
	if id := selection["deno"]; id != "" {
		rt.Deno = filepath.Join(root, "packages", "deno", id, "deno.exe")
	}
	if id := selection["m3u8dl"]; id != "" {
		rt.M3U8 = filepath.Join(root, "packages", "m3u8dl", id, "n_m3u8dl-re.exe")
	}
	if id := selection["ffmpeg"]; id != "" {
		rt.FFmpeg = filepath.Join(root, "packages", "ffmpeg", id)
	}
	return rt, nil
}
func (r *VideoToolRuntime) args() []string {
	js := "deno:" + r.Deno
	if runtime.GOOS != "windows" {
		js = "node:/usr/bin/node"
	}
	return videoArgsForRuntime(js, r.FFmpeg)
}

// Serialize registry initialization only. Hashing a coherent read lease must not
// hold the App mutex and serialize otherwise independent video starts.
func (a *App) managedToolRegistry() (*ToolRegistry, error) {
	a.toolRegistryMu.Lock()
	defer a.toolRegistryMu.Unlock()
	if a.toolRegistry == nil {
		r, e := openToolRegistry(filepath.Join(a.dir, "managed-tools"))
		if e != nil {
			return nil, e
		}
		a.toolRegistry = r
	}
	return a.toolRegistry, nil
}
