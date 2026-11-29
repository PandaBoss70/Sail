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

func TestHLSKeyClassification(t *testing.T) {
	ok := []string{
		`#EXT-X-KEY:METHOD=NONE`,
		`#EXT-X-KEY:METHOD=AES-128,URI="https://k.example/key.bin",IV=0x00000000000000000000000000000001`,
		`#EXT-X-KEY:METHOD=AES-128,URI="k.bin",KEYFORMAT="identity",KEYFORMATVERSIONS="1"`,
	}
	bad := []string{
		`#EXT-X-KEY:METHOD=SAMPLE-AES,URI="skd://abc",KEYFORMAT="com.apple.streamingkeydelivery",KEYFORMATVERSIONS="1"`,
		`#EXT-X-KEY:METHOD=SAMPLE-AES,URI="data:text/plain;base64,AAAA"`,
		`#EXT-X-KEY:METHOD=SAMPLE-AES-CTR,URI="x"`,
		`#EXT-X-KEY:METHOD=AES-128,URI="x",KEYFORMAT="urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed"`,
		`#EXT-X-SESSION-KEY:METHOD=AES-128,URI="x",KEYFORMAT="com.microsoft.playready"`,
		`#EXT-X-KEY:METHOD=CHACHA20,URI="x"`,
		`#EXT-X-KEY:URI="x"`,
		`#EXT-X-KEY:METHOD=,URI="x"`,
	}
	for _, l := range ok {
		if !hlsKeyAllowed(l) {
			t.Fatal("ordinary transport encryption refused:", l)
		}
	}
	for _, l := range bad {
		if hlsKeyAllowed(l) {
			t.Fatal("protected key accepted:", l)
		}
	}
}

func TestScanStreamManifest(t *testing.T) {
	if _, e := scanStreamManifest("#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"x\"\n#EXTINF:2,\na.ts\n"); e != errStreamProtected {
		t.Fatal("sample aes", e)
	}
	if _, e := scanStreamManifest(`<?xml version="1.0"?><MPD><Period><AdaptationSet><ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/></AdaptationSet></Period></MPD>`); e != errStreamProtected {
		t.Fatal("cenc", e)
	}
	if _, e := scanStreamManifest(`<MPD><Period><AdaptationSet><contentprotection schemeIdUri="urn:uuid:9a04f079-9840-4286-ab92-e65be0885f95"/></AdaptationSet></Period></MPD>`); e != errStreamProtected {
		t.Fatal("lowercase element", e)
	}
	if k, e := scanStreamManifest(`<MPD><Period><AdaptationSet><Representation id="1"/></AdaptationSet></Period></MPD>`); e != nil || len(k) != 0 {
		t.Fatal("clear dash refused", e)
	}
	if _, e := scanStreamManifest("not a playlist"); e != errStreamUnchecked {
		t.Fatal("unknown format must fail closed", e)
	}
	kids, e := scanStreamManifest("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nv/low.m3u8?x=1\n#EXT-X-MEDIA:TYPE=AUDIO,URI=\"a/en.m3u8\"\n")
	if e != nil || len(kids) != 2 {
		t.Fatal(kids, e)
	}
}

func TestCheckStreamProtectionFollowsVariantsAndFailsClosed(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/clear.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nv1.m3u8\n"))
	})
	mux.HandleFunc("/v1.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:2,\na.ts\n"))
	})
	mux.HandleFunc("/master-drm.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nclearv.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2\ndrmv.m3u8\n"))
	})
	mux.HandleFunc("/clearv.m3u8", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("#EXTM3U\n#EXTINF:2,\na.ts\n")) })
	mux.HandleFunc("/drmv.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://x\",KEYFORMAT=\"com.apple.streamingkeydelivery\"\n#EXTINF:2,\na.ts\n"))
	})
	mux.HandleFunc("/broken.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nmissing.m3u8\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := srv.Client()
	ctx := context.Background()
	if e := checkStreamProtection(ctx, c, srv.URL+"/clear.m3u8", ""); e != nil {
		t.Fatal("ordinary AES-128 variant refused", e)
	}
	if e := checkStreamProtection(ctx, c, srv.URL+"/master-drm.m3u8", ""); e != errStreamProtected {
		t.Fatal("protected variant behind a master playlist must be found", e)
	}
	if e := checkStreamProtection(ctx, c, srv.URL+"/broken.m3u8", ""); e != errStreamUnchecked {
		t.Fatal("unreadable variant must fail closed", e)
	}
	// Too many playlists to verify fails closed.
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for i := 0; i < streamManifestFetch+2; i++ {
		b.WriteString("#EXT-X-STREAM-INF:BANDWIDTH=1\nclearv.m3u8?n=" + string(rune('a'+i)) + "\n")
	}
	mux.HandleFunc("/many.m3u8", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(b.String())) })
	if e := checkStreamProtection(ctx, c, srv.URL+"/many.m3u8", ""); e != errStreamUnchecked {
		t.Fatal("too many playlists", e)
	}
}

// Real-tool facts for the DRM boundary, on Linux with the real N_m3u8DL-RE (SAIL_STREAM_TEST_BIN) and ffmpeg.
// Ordinary AES-128 HLS (key address inside the playlist) downloads and plays, and Sail allows it. A stream whose
// playlist declares sample encryption is refused by Sail before the tool is started.
func TestStreamAES128AllowedAndProtectedRefusedWithRealTool(t *testing.T) {
	bin := os.Getenv("SAIL_STREAM_TEST_BIN")
	ff, ffErr := exec.LookPath("ffmpeg")
	fp, fpErr := exec.LookPath("ffprobe")
	if bin == "" || ffErr != nil || fpErr != nil {
		t.Skip("needs SAIL_STREAM_TEST_BIN, ffmpeg and ffprobe")
	}
	site := t.TempDir()
	os.WriteFile(filepath.Join(site, "key.bin"), []byte("0123456789abcdef"), 0600)
	os.WriteFile(filepath.Join(site, "keyinfo"), []byte("key.bin\n"+filepath.Join(site, "key.bin")+"\n00000000000000000000000000000001\n"), 0600)
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=4:size=160x120:rate=25", "-f", "lavfi", "-i", "sine=duration=4", "-c:v", "libx264", "-c:a", "aac", "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", "-hls_key_info_file", filepath.Join(site, "keyinfo"), filepath.Join(site, "index.m3u8")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	pl, _ := os.ReadFile(filepath.Join(site, "index.m3u8"))
	if !strings.Contains(string(pl), "METHOD=AES-128") {
		t.Fatal("fixture is not AES-128 encrypted")
	}
	os.WriteFile(filepath.Join(site, "protected.m3u8"), []byte(strings.Replace(string(pl), "METHOD=AES-128", "METHOD=SAMPLE-AES", 1)), 0600)
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	tools := t.TempDir()
	os.Symlink(bin, filepath.Join(tools, "N_m3u8DL-RE"))
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	streamGuardTestAllowLoopback, streamBoundaryEnforced = true, true
	t.Cleanup(func() { streamGuardTestAllowLoopback, streamBoundaryEnforced = false, false })
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	t.Setenv("DOTNET_SYSTEM_GLOBALIZATION_INVARIANT", "1")
	a := testApp(t)
	run := func(id, path string) (*Job, error) {
		a.mu.Lock()
		j := &Job{ID: id, URL: srv.URL + path, Name: "Stream", Status: "downloading", QueueID: "main", Total: -1, IsVideo: true, Extractor: streamExtractor, VideoName: id, Folder: a.state.Folder}
		a.state.Jobs = append(a.state.Jobs, j)
		a.mu.Unlock()
		return j, a.streamDownload(context.Background(), j)
	}
	j, e := run("aes", "/index.m3u8")
	if e != nil {
		t.Fatal("ordinary AES-128 stream failed:", e)
	}
	out, e2 := exec.Command(fp, "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0", filepath.Join(a.jobFolder(j), j.Name)).CombinedOutput()
	if e2 != nil || !strings.Contains(string(out), "h264") {
		t.Fatal("decrypted output does not play:", string(out), e2)
	}
	if _, e := run("drm", "/protected.m3u8"); e != errStreamProtected {
		t.Fatal("protected stream must be refused before the tool runs:", e)
	}
	if entries, _ := os.ReadDir(filepath.Join(a.jobFolder(&Job{Folder: a.state.Folder}), "Video-drm")); len(entries) != 0 {
		t.Fatal("protected stream left files")
	}
}
