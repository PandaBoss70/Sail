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
	rt.useSelection(reg.root, selection)
	return rt, nil
}
func (rt *VideoToolRuntime) useSelection(root string, selection ManagedToolSelection) {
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
}

// damagedManagedGroups names the selected tool groups whose package folder is missing or no longer matches its receipt.
func damagedManagedGroups(reg *ToolRegistry, selection ManagedToolSelection) map[string]bool {
	out := map[string]bool{}
	for group, id := range selection {
		dir := filepath.Join(reg.root, "packages", group, id)
		if reg.validatePackagePath(group, id) != nil || verifyToolPackageReceipt(group, id, dir) != nil || validateManagedToolDirectory(group, dir) != nil {
			out[group] = true
		}
	}
	return out
}

// videoToolRuntimeForStatus is for the tools status check only. Unlike videoToolRuntime it does not fail when a package
// is damaged: it reports which groups are damaged so the check can say "missing" and the repair can start.
// Downloads still use the strict videoToolRuntime.
func (a *App) videoToolRuntimeForStatus() (*VideoToolRuntime, ManagedToolSelection, map[string]bool, error) {
	rt := &VideoToolRuntime{YT: ytBinary(), Deno: toolPath("deno.exe"), FFmpeg: toolPath("."), M3U8: streamBinary(), release: func() {}}
	if runtime.GOOS != "windows" {
		return rt, ManagedToolSelection{}, map[string]bool{}, nil
	}
	reg, e := a.managedToolRegistry()
	if e != nil {
		return nil, nil, nil, e
	}
	selection, release := reg.acquire()
	rt.release = release
	rt.useSelection(reg.root, selection)
	return rt, selection, damagedManagedGroups(reg, selection), nil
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
		r, e := openToolRegistryRepairable(filepath.Join(a.dir, "managed-tools"))
		if e != nil {
			return nil, e
		}
		a.toolRegistry = r
	}
	return a.toolRegistry, nil
}
