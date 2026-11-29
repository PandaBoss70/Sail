package main

import (
	"runtime"
	"strings"
	"testing"
)

func TestRuntimeArgsKeepCoherentGroupPaths(t *testing.T) {
	r := VideoToolRuntime{YT: "chosen-yt", Deno: "chosen-deno", FFmpeg: "chosen-ffmpeg"}
	args := r.args()
	for i, v := range args {
		if v == "--ffmpeg-location" && args[i+1] != "chosen-ffmpeg" {
			t.Fatal(args)
		}
		if v == "--js-runtimes" && runtime.GOOS == "windows" && args[i+1] != "deno:chosen-deno" {
			t.Fatal(args)
		}
	}
	if !strings.Contains(strings.Join(args, " "), "--no-update") {
		t.Fatal("self-update protection lost")
	}
}
func TestRuntimeReleaseBundledNoopSafe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bundled platform fixture")
	}
	a := testApp(t)
	r, e := a.videoToolRuntime()
	if e != nil {
		t.Fatal(e)
	}
	r.release()
	r.release()
	if r.YT != ytBinary() {
		t.Fatal("bundled fallback changed")
	}
}

func TestRuntimeArgsRequiredExactlyOnce(t *testing.T) {
	r := VideoToolRuntime{Deno: "chosen-deno", FFmpeg: "chosen-ffmpeg"}
	a := r.args()
	for _, key := range []string{"--ffmpeg-location", "--js-runtimes", "--no-update", "--ignore-config", "--no-exec"} {
		n := 0
		for _, v := range a {
			if v == key {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%s count %d", key, n)
		}
	}
}
