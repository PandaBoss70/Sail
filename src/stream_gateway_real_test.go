package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Real N_m3u8DL-RE through the gateway (SAIL_STREAM_TEST_BIN, ffmpeg, ffprobe needed; Linux only). Each variant is a
// playlist shape the gateway must carry: plain TS, AES-128 with a key file, fragmented mp4 with an init map.
func realStreamEnv(t *testing.T) (bin, ff, fp string) {
	bin = os.Getenv("SAIL_STREAM_TEST_BIN")
	var e1, e2 error
	ff, e1 = exec.LookPath("ffmpeg")
	fp, e2 = exec.LookPath("ffprobe")
	if bin == "" || e1 != nil || e2 != nil {
		t.Skip("needs SAIL_STREAM_TEST_BIN, ffmpeg and ffprobe")
	}
	return
}

func runRealStream(t *testing.T, bin, ff, fp, site string, srv *httptest.Server, name string) (*App, *Job, error) {
	tools := t.TempDir()
	os.Symlink(bin, filepath.Join(tools, "N_m3u8DL-RE"))
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	ou, _ := url.Parse(srv.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort, streamBoundaryEnforced = true, ou.Port(), true
	t.Cleanup(func() {
		streamGuardTestAllowLoopback, streamGuardTestOnlyPort, streamBoundaryEnforced = false, "", false
	})
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	t.Setenv("DOTNET_SYSTEM_GLOBALIZATION_INVARIANT", "1")
	a := testApp(t)
	a.mu.Lock()
	j := &Job{ID: name, URL: srv.URL + "/index.m3u8", Name: "Stream", Status: "downloading", QueueID: "main", Total: -1, IsVideo: true, Extractor: streamExtractor, VideoName: name, Folder: a.state.Folder}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Unlock()
	return a, j, a.streamDownload(context.Background(), j)
}

func TestRealToolThroughGatewayCarriesTSAESAndFMP4(t *testing.T) {
	bin, ff, fp := realStreamEnv(t)
	for _, v := range []struct {
		name string
		args []string
	}{
		{"plain", nil},
		{"aes", []string{"-hls_key_info_file"}},
		{"fmp4", []string{"-hls_segment_type", "fmp4"}},
	} {
		t.Run(v.name, func(t *testing.T) {
			site := t.TempDir()
			args := []string{"-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=4:size=160x120:rate=25", "-f", "lavfi", "-i", "sine=duration=4", "-c:v", "libx264", "-c:a", "aac"}
			if v.name == "aes" {
				os.WriteFile(filepath.Join(site, "k.key"), []byte("0123456789abcdef"), 0600)
				os.WriteFile(filepath.Join(site, "k.info"), []byte("k.key\n"+filepath.Join(site, "k.key")+"\n"), 0600)
				args = append(args, "-hls_key_info_file", filepath.Join(site, "k.info"))
			} else {
				args = append(args, v.args...)
			}
			args = append(args, "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", filepath.Join(site, "index.m3u8"))
			if out, e := exec.Command(ff, args...).CombinedOutput(); e != nil {
				t.Fatal(string(out))
			}
			srv := httptest.NewServer(http.FileServer(http.Dir(site)))
			defer srv.Close()
			a, j, e := runRealStream(t, bin, ff, fp, site, srv, v.name)
			if e != nil {
				t.Fatal(v.name, e)
			}
			f := filepath.Join(a.jobFolder(j), j.Name)
			if st, e := os.Stat(f); e != nil || st.Size() < 1000 {
				t.Fatal("no output", f, e)
			}
		})
	}
}

// A playlist that names a literal address on another port: the real tool is never told about it, and that server gets nothing.
func TestRealToolThroughGatewayNeverReachesALiteralAddress(t *testing.T) {
	bin, ff, fp := realStreamEnv(t)
	var hits int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1); w.Write([]byte("INTERNAL")) }))
	defer other.Close()
	site := t.TempDir()
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=4:size=160x120:rate=25", "-c:v", "libx264", "-g", "25", "-force_key_frames", "expr:gte(t,n_forced*2)", "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", filepath.Join(site, "index.m3u8")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	b, _ := os.ReadFile(filepath.Join(site, "index.m3u8"))
	s := strings.Replace(string(b), "index1.ts", other.URL+"/index1.ts", 1)
	if s == string(b) {
		t.Fatal("fixture has no second segment")
	}
	os.WriteFile(filepath.Join(site, "index.m3u8"), []byte(s), 0600)
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	a, j, e := runRealStream(t, bin, ff, fp, site, srv, "lit")
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("the literal-address server was contacted")
	}
	if e == nil {
		if st, _ := os.Stat(filepath.Join(a.jobFolder(j), j.Name)); st != nil {
			t.Log("note: tool finished with a missing segment")
		}
		t.Fatal("a stream with a refused segment must not be reported complete")
	}
}

// With the quota on, the real tool's stream job runs (it is no longer refused for being unbounded) and its bytes are counted.
func TestRealStreamJobRunsUnderTheQuotaAndIsCounted(t *testing.T) {
	bin, ff, fp := realStreamEnv(t)
	site := t.TempDir()
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=4:size=160x120:rate=25", "-c:v", "libx264", "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", filepath.Join(site, "index.m3u8")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	var size int64
	ents, _ := os.ReadDir(site)
	for _, en := range ents {
		if strings.HasSuffix(en.Name(), ".ts") {
			st, _ := en.Info()
			size += st.Size()
		}
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	tools := t.TempDir()
	os.Symlink(bin, filepath.Join(tools, "N_m3u8DL-RE"))
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	ou, _ := url.Parse(srv.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort, streamBoundaryEnforced = true, ou.Port(), true
	t.Cleanup(func() {
		streamGuardTestAllowLoopback, streamGuardTestOnlyPort, streamBoundaryEnforced = false, "", false
	})
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	t.Setenv("DOTNET_SYSTEM_GLOBALIZATION_INVARIANT", "1")
	a := testApp(t)
	if e := a.configureDownloadQuota(true, 1<<30, 3600, false); e != nil {
		t.Fatal(e)
	}
	defer a.downloadQuotaRelease()
	a.mu.Lock()
	j := &Job{ID: "qs", URL: srv.URL + "/index.m3u8", Name: "Stream", Status: "downloading", QueueID: "main", Total: -1, IsVideo: true, Extractor: streamExtractor, VideoName: "qs", Folder: a.state.Folder}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Unlock()
	before := a.downloadQuota.snapshot().Charged
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal("job did not complete under the quota:", j.Status, j.Error)
	}
	if got := a.downloadQuota.snapshot().Charged - before; got < size {
		t.Fatal("quota counted", got, "but segments alone are", size)
	}
}

func runRealStreamURL(t *testing.T, bin, ff, fp string, srv *httptest.Server, path, name string) (*App, *Job, error) {
	tools := t.TempDir()
	os.Symlink(bin, filepath.Join(tools, "N_m3u8DL-RE"))
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	ou, _ := url.Parse(srv.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort, streamBoundaryEnforced = true, ou.Port(), true
	t.Cleanup(func() {
		streamGuardTestAllowLoopback, streamGuardTestOnlyPort, streamBoundaryEnforced = false, "", false
	})
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	t.Setenv("DOTNET_SYSTEM_GLOBALIZATION_INVARIANT", "1")
	a := testApp(t)
	a.mu.Lock()
	j := &Job{ID: name, URL: srv.URL + path, Name: "Stream", Status: "downloading", QueueID: "main", Total: -1, IsVideo: true, Extractor: streamExtractor, VideoName: name, Folder: a.state.Folder}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Unlock()
	return a, j, a.streamDownload(context.Background(), j)
}

// DASH through the gateway with the real tool: relative templates, and an absolute BaseURL on the same server.
func TestRealToolThroughGatewayCarriesDASH(t *testing.T) {
	bin, ff, fp := realStreamEnv(t)
	site := t.TempDir()
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=6:size=160x120:rate=25", "-c:v", "libx264", "-g", "50", "-keyint_min", "50", "-sc_threshold", "0", "-f", "dash", "-seg_duration", "2", "-use_template", "1", "-use_timeline", "0", filepath.Join(site, "index.mpd")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	for _, variant := range []string{"relative", "absolute"} {
		t.Run(variant, func(t *testing.T) {
			var srv *httptest.Server
			h := http.FileServer(http.Dir(site))
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if variant == "absolute" && r.URL.Path == "/abs.mpd" {
					b, _ := os.ReadFile(filepath.Join(site, "index.mpd"))
					s := strings.Replace(string(b), "<Period", "<BaseURL>http://"+r.Host+"/</BaseURL><Period", 1)
					w.Write([]byte(s))
					return
				}
				h.ServeHTTP(w, r)
			}))
			defer srv.Close()
			path := "/index.mpd"
			if variant == "absolute" {
				path = "/abs.mpd"
			}
			a, j, e := runRealStreamURL(t, bin, ff, fp, srv, path, "dash"+variant)
			if e != nil {
				t.Fatal(e)
			}
			if st, e := os.Stat(filepath.Join(a.jobFolder(j), j.Name)); e != nil || st.Size() < 1000 {
				t.Fatal("no output", e)
			}
		})
	}
}

// Crafted playlists that name another server in forms a parser could miss. The real tool is never told about them;
// that server gets zero requests and no job is reported complete.
func TestRealToolCraftedPlaylistsNeverReachOtherServer(t *testing.T) {
	bin, ff, fp := realStreamEnv(t)
	var hits int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1); w.Write([]byte("INTERNAL")) }))
	defer other.Close()
	site := t.TempDir()
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=2:size=160x120:rate=25", "-c:v", "libx264", "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", filepath.Join(site, "good.m3u8")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	o := other.URL
	crafted := map[string]string{
		"lone-cr":     "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-KEY:METHOD=AES-128\r,URI=\"" + o + "/k\"\n#EXTINF:2,\ngood0.ts\n#EXT-X-ENDLIST\n",
		"spaced-uri":  "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MAP:URI = \"" + o + "/i.mp4\"\n#EXTINF:2,\ngood0.ts\n#EXT-X-ENDLIST\n",
		"bom-segment": "\ufeff#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n" + o + "/s.ts\n#EXT-X-ENDLIST\n",
		"define":      "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-DEFINE:NAME=\"h\",VALUE=\"" + o + "\"\n#EXTINF:2,\n{$h}/s.ts\n#EXT-X-ENDLIST\n",
		"daterange":   "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-DATERANGE:ID=\"a\",START-DATE=\"2026-01-01T00:00:00Z\",X-ASSET-URI=\"" + o + "/a\"\n#EXTINF:2,\ngood0.ts\n#EXT-X-ENDLIST\n",
		"steering":    "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"" + o + "/s\",PATHWAY-ID=\"a\"\n#EXTINF:2,\ngood0.ts\n#EXT-X-ENDLIST\n",
	}
	for name, body := range crafted {
		os.WriteFile(filepath.Join(site, name+".m3u8"), []byte(body), 0600)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	for name := range crafted {
		t.Run(name, func(t *testing.T) {
			a, j, e := runRealStreamURL(t, bin, ff, fp, srv, "/"+name+".m3u8", name)
			if e == nil || j.Status == "complete" {
				t.Fatal("crafted playlist was accepted", a != nil)
			}
			if atomic.LoadInt32(&hits) != 0 {
				t.Fatal("the other server was contacted")
			}
		})
	}
}

// A DASH manifest whose segment template names another server by literal address: the gateway maps it below a
// directory entry, the address check refuses it, and that server gets nothing.
func TestRealToolDASHTemplateToOtherServerIsNeverReached(t *testing.T) {
	bin, ff, fp := realStreamEnv(t)
	var hits int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1); w.Write([]byte("INTERNAL")) }))
	defer other.Close()
	site := t.TempDir()
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=6:size=160x120:rate=25", "-c:v", "libx264", "-g", "50", "-keyint_min", "50", "-sc_threshold", "0", "-f", "dash", "-seg_duration", "2", "-use_template", "1", "-use_timeline", "0", filepath.Join(site, "index.mpd")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	b, _ := os.ReadFile(filepath.Join(site, "index.mpd"))
	s := strings.Replace(string(b), `media="chunk-`, `media="`+other.URL+`/chunk-`, 1)
	if s == string(b) {
		t.Fatal("fixture has no media template")
	}
	os.WriteFile(filepath.Join(site, "evil.mpd"), []byte(s), 0600)
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	_, j, e := runRealStreamURL(t, bin, ff, fp, srv, "/evil.mpd", "evil")
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("the other server was contacted")
	}
	if e == nil || j.Status == "complete" {
		t.Fatal("a stream with refused segments must not be reported complete")
	}
}
