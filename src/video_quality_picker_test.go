package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeVideoTool installs a stand-in yt-dlp: addresses containing "empty" answer with no formats at all,
// everything else is an unsupported URL, like the cyberfile.me link in the reported log.
func fakeVideoTool(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake tool is a shell script")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n*empty*) echo '{\"title\":\"x\",\"formats\":[]}' ;;\n*) echo 'ERROR: Unsupported URL' >&2; exit 1 ;;\nesac\n"
	if e := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0755); e != nil {
		t.Fatal(e)
	}
	t.Setenv("SAIL_VIDEO_TOOLS", dir)
}

func pendingOf(a *App) (string, string) {
	a.videoPendingMu.Lock()
	defer a.videoPendingMu.Unlock()
	return a.pendingVideoURL, a.pendingVideoView
}

// The reported sequence: a candidate whose inspection fails (unsupported URL) stayed "waiting" and refused
// the next video sent from the browser minutes later, so choosing formats for it opened nothing. A failed
// inspection by the candidate's own quality window must free the slot.
func TestFailedVideoInspectionFreesCandidate(t *testing.T) {
	fakeVideoTool(t)
	a := testApp(t)
	a.desktop = true
	if code := videoHandoff(t, a, "https://example.test/unsupported"); code != 200 {
		t.Fatalf("first video %d", code)
	}
	_, view := pendingOf(a)
	w := repairRequest(t, a, "video-info", map[string]interface{}{"URL": "https://example.test/unsupported", "View": view})
	if w.Code != 400 {
		t.Fatalf("unsupported inspection = %d %s", w.Code, w.Body.String())
	}
	if url, _ := pendingOf(a); url != "" {
		t.Fatalf("failed candidate still waiting: %q", url)
	}
	if code := videoHandoff(t, a, "https://example.test/next"); code != 200 {
		t.Fatalf("next video refused after failed inspection: %d", code)
	}
}

// An inspection with no playable formats (empty format list) is the same dead candidate.
func TestEmptyFormatsInspectionFreesCandidate(t *testing.T) {
	fakeVideoTool(t)
	a := testApp(t)
	a.desktop = true
	if code := videoHandoff(t, a, "https://example.test/empty"); code != 200 {
		t.Fatalf("first video %d", code)
	}
	_, view := pendingOf(a)
	w := repairRequest(t, a, "video-info", map[string]interface{}{"URL": "https://example.test/empty", "View": view})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "No confirmed playable") {
		t.Fatalf("empty formats = %d %s", w.Code, w.Body.String())
	}
	if url, _ := pendingOf(a); url != "" {
		t.Fatalf("empty-format candidate still waiting: %q", url)
	}
	if code := videoHandoff(t, a, "https://example.test/next"); code != 200 {
		t.Fatalf("next video refused after empty formats: %d", code)
	}
}

// A failed inspection from another window (or the main window, which sends no view) must not free a
// candidate a quality window is still showing.
func TestFailedInspectionFromOtherViewKeepsCandidate(t *testing.T) {
	fakeVideoTool(t)
	for _, view := range []string{"", "some-other-view"} {
		a := testApp(t)
		a.desktop = true
		if code := videoHandoff(t, a, "https://example.test/unsupported"); code != 200 {
			t.Fatalf("first video %d", code)
		}
		w := repairRequest(t, a, "video-info", map[string]interface{}{"URL": "https://example.test/unsupported", "View": view})
		if w.Code != 400 {
			t.Fatalf("view %q: inspection = %d", view, w.Code)
		}
		if url, _ := pendingOf(a); url != "https://example.test/unsupported" {
			t.Fatalf("view %q freed another window's candidate: %q", view, url)
		}
	}
}

// Choosing a format consumes the candidate: the next video must not be refused just because the quality
// window has not closed yet. Choosing a format for a different address leaves the candidate alone.
func TestVideoAddConsumesCandidate(t *testing.T) {
	fakeVideoTool(t)
	a := testApp(t)
	a.desktop = true
	if code := videoHandoff(t, a, "https://example.test/one"); code != 200 {
		t.Fatalf("first video %d", code)
	}
	other := cacheVideoInspection(a, "https://example.test/other", []VideoChoice{{ID: "v0", Label: "720p", Height: 720, Format: "all", FormatIDs: []string{"v"}}})
	if w := repairRequest(t, a, "video-add", map[string]interface{}{"URL": "https://example.test/other", "Inspection": other, "ChoiceID": "v0"}); w.Code != 200 {
		t.Fatalf("add other = %d %s", w.Code, w.Body.String())
	}
	if url, _ := pendingOf(a); url != "https://example.test/one" {
		t.Fatalf("adding another video dropped the waiting candidate: %q", url)
	}
	token := cacheVideoInspection(a, "https://example.test/one", []VideoChoice{{ID: "v0", Label: "720p", Height: 720, Format: "all", FormatIDs: []string{"v"}}})
	if w := repairRequest(t, a, "video-add", map[string]interface{}{"URL": "https://example.test/one", "Inspection": token, "ChoiceID": "v0"}); w.Code != 200 {
		t.Fatalf("add candidate = %d %s", w.Code, w.Body.String())
	}
	if url, _ := pendingOf(a); url != "" {
		t.Fatalf("chosen candidate still waiting: %q", url)
	}
	if code := videoHandoff(t, a, "https://example.test/two"); code != 200 {
		t.Fatalf("next video refused after choosing a format: %d", code)
	}
}

// The quality window binds to its candidate by view id, so state must carry that id.
func TestStateCarriesPendingVideoView(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	if code := videoHandoff(t, a, "https://example.test/one"); code != 200 {
		t.Fatalf("first video %d", code)
	}
	_, view := pendingOf(a)
	r := httptest.NewRequest("GET", "http://"+a.host+"/"+a.token+"/state", nil)
	r.Header.Set("X-Sail", "1")
	w := httptest.NewRecorder()
	a.handler(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("state = %d %s", w.Code, w.Body.String())
	}
	var body map[string]interface{}
	if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
		t.Fatal(e)
	}
	if body["pendingVideoView"] != view || view == "" {
		t.Fatalf("state pendingVideoView = %v, want %q", body["pendingVideoView"], view)
	}
}

// The page side of the same bug: choosing a format gated the review window on a full state refresh
// (action() awaits refresh() before returning), an empty format list rendered nothing, and a quality
// window adopted any waiting candidate instead of only its own.
func TestQualityPickerPageWiring(t *testing.T) {
	raw, e := os.ReadFile("app.js")
	if e != nil {
		t.Fatal(e)
	}
	js := string(raw)
	for _, want := range []string{
		"state.pendingVideoView === auxID",
		"View:auxKind==='quality'?auxID:''",
		"if(!choices.length){box.append(text('p','error',st('No confirmed playable source formats are available.')));return}",
		"const r = await api('video-add'",
		"await api('review-window',{ID:r.id})",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js missing %q", want)
		}
	}
	if strings.Contains(js, "await action('video-add'") || strings.Contains(js, "await action('review-window',{ID:r.id})") {
		t.Error("choosing a format still gates the review window on a state refresh")
	}
}

// Regular-download metadata (auto match, Search title, embed) was removed in 5.3: it polled a metadata
// lookup for every download row on every refresh, including inside the quality window after a format was
// chosen. Its routes and page hooks must stay gone; torrent metadata must stay.
func TestRegularDownloadMetadataRemovedTorrentKept(t *testing.T) {
	a := testApp(t)
	for _, route := range []string{"job-meta", "job-meta-embed"} {
		if w := repairRequest(t, a, route, map[string]interface{}{"ID": "x"}); w.Code == 200 {
			t.Fatalf("%s still answers 200: %s", route, w.Body.String())
		}
	}
	for _, file := range []string{"app.js", "contextmenu_ui.js", "main.go"} {
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(raw), "jobMeta") || strings.Contains(string(raw), "job-meta") {
			t.Errorf("%s still hooks regular-download metadata", file)
		}
	}
	for file, want := range map[string]string{"torrent_api.go": "a.metaLookup(", "torrents_ui.js": "Search title", "media_meta.go": "func (a *App) metaLookup("} {
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if !strings.Contains(string(raw), want) {
			t.Errorf("torrent metadata missing from %s (%q)", file, want)
		}
	}
	if _, e := os.Stat("job_meta.go"); !os.IsNotExist(e) {
		t.Error("job_meta.go still present")
	}
}
