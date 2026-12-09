package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestToolReleaseCatalogTrustBoundaries(t *testing.T) {
	valid := toolProviderRelease{Tag: "2026.11.23", Page: "https://github.com/yt-dlp/yt-dlp/releases/tag/2026.11.23", Assets: []toolReleaseAsset{{Name: "yt-dlp.exe", URL: "https://github.com/yt-dlp/yt-dlp/releases/download/2026.11.23/yt-dlp.exe", Digest: "sha256:" + strings.Repeat("a", 64), Size: 123}}}
	if rs := selectToolReleases("yt-dlp", []toolProviderRelease{valid}); len(rs) != 1 || rs[0].SHA256 != strings.Repeat("a", 64) {
		t.Fatal(rs)
	}
	for _, bad := range []string{"https://evil.test/yt-dlp.exe", "http://github.com/yt-dlp/yt-dlp/releases/download/a/yt-dlp.exe", "https://github.com.evil.test/yt-dlp/yt-dlp/releases/download/a/yt-dlp.exe", "https://github.com/other/repo/releases/download/a/yt-dlp.exe", "https://x@github.com/yt-dlp/yt-dlp/releases/download/a/yt-dlp.exe"} {
		v := valid
		v.Assets = append([]toolReleaseAsset(nil), valid.Assets...)
		v.Assets[0].URL = bad
		if len(selectToolReleases("yt-dlp", []toolProviderRelease{v})) != 0 {
			t.Fatal(bad)
		}
	}
	for _, field := range []string{"draft", "prerelease", "hash", "size", "name"} {
		v := valid
		v.Assets = append([]toolReleaseAsset(nil), valid.Assets...)
		switch field {
		case "draft":
			v.Draft = true
		case "prerelease":
			v.Prerelease = true
		case "hash":
			v.Assets[0].Digest = "sha256:bad"
		case "size":
			v.Assets[0].Size = 0
		case "name":
			v.Assets[0].Name = "yt-dlp_x86.exe"
		}
		if len(selectToolReleases("yt-dlp", []toolProviderRelease{v})) != 0 {
			t.Fatal(field)
		}
	}
	if !toolReleaseAssetMatches("ffmpeg", "ffmpeg-9.1-full_build-shared.zip") || toolReleaseAssetMatches("ffmpeg", "ffmpeg-9.1-full_build.zip") {
		t.Fatal("bundle boundary")
	}
}
func TestToolAPIRequiresOriginAndHeader(t *testing.T) {
	a := testApp(t)
	for _, tc := range []struct{ header, origin string }{{"", ""}, {"1", "https://evil.test"}} {
		r := httptest.NewRequest(http.MethodPost, "http://"+a.host+"/tools", strings.NewReader(`{"Action":"status"}`))
		r.Header.Set("X-Sail", tc.header)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		a.toolsAPI(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
}
func TestToolStatusMissingAndNoInstall(t *testing.T) {
	t.Setenv("SAIL_VIDEO_TOOLS", t.TempDir())
	statuses := localToolStatuses(context.Background())
	if len(statuses) != 5 {
		t.Fatal(statuses)
	}
	for _, s := range statuses {
		if s.Error != "Not installed" {
			t.Fatal(s)
		}
	}
	b, _ := json.Marshal(statuses)
	if len(b) == 0 {
		t.Fatal("empty status")
	}
}

// A status answer is built once and reused: asking again must not start another version probe, and an install or
// a profile change must drop the answer so the next check reads the new files.
func TestToolStatusCachedAndInvalidated(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix fixture scripts")
	}
	dir := t.TempDir()
	t.Setenv("SAIL_VIDEO_TOOLS", dir)
	count := filepath.Join(dir, "probes")
	for _, name := range []string{"yt-dlp", "deno.exe", "ffmpeg", "ffprobe"} {
		script := "#!/bin/sh\necho " + name + " >> '" + count + "'\necho '" + name + " 1.0'\n"
		if e := os.WriteFile(filepath.Join(dir, name), []byte(script), 0755); e != nil {
			t.Fatal(e)
		}
	}
	probes := func() int {
		b, _ := os.ReadFile(count)
		return len(strings.Fields(string(b)))
	}
	a := testApp(t)
	invalidateToolStatus()
	if _, ready := a.toolStatusAnswer(false); ready {
		t.Fatal("a cold status must answer at once instead of waiting for the probes")
	}
	answer := waitToolStatus(t, a)
	if probes() != 4 {
		t.Fatalf("the first answer ran %d probes, want 4", probes())
	}
	if !strings.Contains(string(answer.body), `"Version":"yt-dlp 1.0"`) {
		t.Fatalf("versions missing from the answer: %s", answer.body)
	}
	if again, ready := a.toolStatusAnswer(false); !ready || string(again.body) != string(answer.body) {
		t.Fatal("the cached answer was not reused")
	}
	if probes() != 4 {
		t.Fatalf("a cached status ran %d more probes", probes()-4)
	}
	// An install or an update changes the files, so the answer is dropped and built again from them.
	invalidateToolStatus()
	if _, ready := a.toolStatusAnswer(false); ready {
		t.Fatal("invalidate kept the old answer")
	}
	waitToolStatus(t, a)
	if probes() != 8 {
		t.Fatalf("after an install the answer ran %d probes, want 8", probes())
	}
}

// The status request itself never waits for the probes: with no answer ready it says "checking" and the work goes on
// behind it.
func TestToolStatusRequestDoesNotWait(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix fixture scripts")
	}
	dir := t.TempDir()
	t.Setenv("SAIL_VIDEO_TOOLS", dir)
	for _, name := range []string{"yt-dlp", "deno.exe", "ffmpeg", "ffprobe"} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nsleep 1\necho '"+name+" 1.0'\n"), 0755); e != nil {
			t.Fatal(e)
		}
	}
	a := testApp(t)
	invalidateToolStatus()
	ask := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://"+a.host+"/tools", strings.NewReader(`{"Action":"status"}`))
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.toolsAPI(w, r)
		return w
	}
	started := time.Now()
	w := ask()
	waited := time.Since(started)
	t.Logf("cold status request answered in %v while the four probes run", waited)
	if waited > 900*time.Millisecond {
		t.Fatalf("the status request waited %v for the probes", waited)
	}
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"checking":true`) {
		t.Fatalf("cold status answered %d: %s", w.Code, w.Body.String())
	}
	waitToolStatus(t, a)
	w = ask()
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `yt-dlp 1.0`) || strings.Contains(w.Body.String(), `"checking"`) {
		t.Fatalf("ready status answered %d: %s", w.Code, w.Body.String())
	}
}

// waitToolStatus waits for the background answer to arrive.
func waitToolStatus(t *testing.T, a *App) toolStatusAnswer {
	t.Helper()
	for i := 0; i < 900; i++ {
		if answer, ready := a.toolStatusAnswer(false); ready {
			if answer.err != "" {
				t.Fatalf("the status answer failed: %s", answer.err)
			}
			return answer
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the status answer was never computed")
	return toolStatusAnswer{}
}

func TestToolProbeBoundActualChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix controlled child fixture")
	}
	var output toolProbeBuffer
	cmd := exec.Command("sh", "-c", "head -c 20000000 /dev/zero")
	cmd.Stdout = &output
	if e := cmd.Run(); e == nil {
		t.Fatal("oversize child accepted")
	}
	if output.data.Len() > 65536 {
		t.Fatal("probe buffer overflow", output.data.Len())
	}
}

// The release list is read in the background: the request that starts it answers at once, a second request while it
// runs does not start a second read, and the page collects the answer separately.
func TestToolReleasesAnswerBeforeTheReadFinishes(t *testing.T) {
	gate := make(chan struct{})
	var calls int32
	old := toolReleasesFetch
	toolReleasesFetch = func(context.Context, string) ([]ToolRelease, error) {
		atomic.AddInt32(&calls, 1)
		<-gate
		return []ToolRelease{{Version: "2026.11.23"}}, nil
	}
	defer func() { toolReleasesFetch = old }()
	started := time.Now()
	startToolReleases("yt-dlp")
	waited := time.Since(started)
	t.Logf("the releases request answered in %v while the release list read is still open", waited)
	if waited > 2*time.Second {
		t.Fatalf("starting the read waited %v", waited)
	}
	if st := toolReleasesAnswer("yt-dlp"); !st.Running {
		t.Fatalf("a read in progress must say so: %+v", st)
	}
	for i := 0; i < 600 && atomic.LoadInt32(&calls) == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	startToolReleases("yt-dlp")
	time.Sleep(50 * time.Millisecond)
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("a second request started %d reads, want 1", n)
	}
	close(gate)
	var st toolReleasesState
	for i := 0; i < 600; i++ {
		st = toolReleasesAnswer("yt-dlp")
		if !st.Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Running || st.Error != "" || len(st.Releases) != 1 || st.Releases[0].Version != "2026.11.23" {
		t.Fatalf("release answer: %+v", st)
	}
}
