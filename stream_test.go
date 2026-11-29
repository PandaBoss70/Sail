package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseStreamProgress(t *testing.T) {
	for line, want := range map[string]int64{
		"Vid Kbps ━━━━━━ 1/1 100.00% 105.57KB - 00:00:00": 108103,
		"Vid 3/10 30.00% 2MB - 00:00:04":                  2 << 20,
		"Aud 9/10 90.00%1.5GB":                            int64(1.5 * (1 << 30)),
	} {
		got, ok := parseStreamProgress(line)
		if !ok || got < want-2 || got > want+2 {
			t.Fatalf("%q -> %d %v, want %d", line, got, ok, want)
		}
	}
	for _, line := range []string{"", "Loading URL: http://x/index.m3u8", "1/1 100% garbage", "5/5 50.00% 9XB"} {
		if _, ok := parseStreamProgress(line); ok {
			t.Fatal("accepted", line)
		}
	}
}

func TestRedactStreamTextKeepsOnlyHost(t *testing.T) {
	out := redactStreamText("fail https://cdn.example.com/a/b.m3u8?token=SECRET&x=1 and http://u:p@h.test/x#frag")
	if strings.Contains(out, "SECRET") || strings.Contains(out, "token") || strings.Contains(out, "u:p") || strings.Contains(out, "frag") || strings.Contains(out, "/a/b") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "cdn.example.com") {
		t.Fatal(out)
	}
}

func TestStreamArgsAreFixedAndNeverCarryKeys(t *testing.T) {
	rt := &VideoToolRuntime{FFmpeg: "/tools"}
	j := &Job{URL: "https://example.com/v.m3u8?a=b", Referrer: "https://example.com/page"}
	args := streamArgs(rt, j, "/out", "/out/.t", "clip", "http://127.0.0.1:9", 512*1024)
	if args[0] != j.URL {
		t.Fatal("URL must be the first positional value", args)
	}
	joined := strings.Join(args, " ")
	for _, bad := range []string{"--key", "--custom-hls-key", "--decryption", "--key-text-file", "--mux-import", "--custom-hls-method"} {
		if strings.Contains(joined, bad) {
			t.Fatal("forbidden option", bad)
		}
	}
	if !strings.Contains(joined, "--use-system-proxy false") || !strings.Contains(joined, "--custom-proxy http://127.0.0.1:9") || !strings.Contains(joined, "-R 512K") || !strings.Contains(joined, "Referer: https://example.com/page") {
		t.Fatal(joined)
	}
	j.Referrer = "javascript:alert(1)"
	if strings.Contains(strings.Join(streamArgs(rt, j, "/out", "/t", "c", "http://127.0.0.1:9", 0), " "), "Referer") {
		t.Fatal("invalid referrer passed")
	}
}

func TestStreamErrorsAreFriendlyAndKeepNoToken(t *testing.T) {
	m := friendlyStreamError(redactStreamText("ERROR HTTP 403 for https://h.example/x.m3u8?sig=ABC"))
	if strings.Contains(m, "ABC") || strings.Contains(m, "sig=") {
		t.Fatal(m)
	}
	if !strings.Contains(friendlyStreamError("CENC encrypted"), "licence") {
		t.Fatal("DRM text")
	}
}

// Real-tool test on Linux: SAIL_STREAM_TEST_BIN is the Linux N_m3u8DL-RE build, ffmpeg must be on PATH.
// It proves the argument list works with the real program. It does not prove Windows behaviour.
func TestStreamDownloadWithRealTool(t *testing.T) {
	bin := os.Getenv("SAIL_STREAM_TEST_BIN")
	ff, ffErr := exec.LookPath("ffmpeg")
	if bin == "" || ffErr != nil {
		t.Skip("set SAIL_STREAM_TEST_BIN to a Linux N_m3u8DL-RE and install ffmpeg to run")
	}
	site := t.TempDir()
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=4:size=160x120:rate=25", "-f", "lavfi", "-i", "sine=duration=4", "-c:v", "libx264", "-c:a", "aac", "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", filepath.Join(site, "index.m3u8")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	tools := t.TempDir()
	os.Symlink(bin, filepath.Join(tools, "N_m3u8DL-RE"))
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	if fp, e := exec.LookPath("ffprobe"); e == nil {
		os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	}
	streamGuardTestAllowLoopback, streamBoundaryEnforced = true, true
	t.Cleanup(func() { streamGuardTestAllowLoopback, streamBoundaryEnforced = false, false })
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	t.Setenv("DOTNET_SYSTEM_GLOBALIZATION_INVARIANT", "1")
	a := testApp(t)
	a.mu.Lock()
	j := &Job{ID: "s1", URL: srv.URL + "/index.m3u8", Name: "Stream", Status: "downloading", QueueID: "main", Total: -1, IsVideo: true, Extractor: streamExtractor, VideoName: "clip", Folder: a.state.Folder}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Unlock()
	if e := a.streamDownload(context.Background(), j); e != nil {
		t.Fatal(e, j.Error)
	}
	f := filepath.Join(a.jobFolder(j), j.Name)
	st, e := os.Stat(f)
	if e != nil || st.Size() < 1000 || !strings.HasSuffix(f, ".mkv") {
		t.Fatal("no real output", f, e)
	}
	// A second run on the same folder refuses instead of overwriting.
	if a.streamDownload(context.Background(), j) == nil {
		t.Fatal("existing output must not be overwritten")
	}
	if _, e := os.Stat(f); e != nil {
		t.Fatal("output lost")
	}
}
