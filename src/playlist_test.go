package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParsePlaylist(t *testing.T) {
	_, _, e := parsePlaylist([]byte(`{"_type":"video","title":"x"}`))
	if e == nil {
		t.Fatal("a single video is not a playlist")
	}
	title, en, e := parsePlaylist([]byte(`{"_type":"playlist","title":" Mix ","entries":[{"title":"A","url":"https://example.test/a","duration":61},{"title":"[Private video]","url":"https://example.test/b"},{"title":"C","url":"javascript:alert(1)"}]}`))
	if e != nil || title != "Mix" || len(en) != 3 {
		t.Fatal(e, title, en)
	}
	if en[0].Unavailable || !en[1].Unavailable || !en[2].Unavailable {
		t.Fatal("unavailable marking wrong", en)
	}
}

func TestPickPlaylistChoice(t *testing.T) {
	cs := []VideoChoice{
		{ID: "v0", Height: 360, FPS: 30}, {ID: "v1", Height: 720, FPS: 30}, {ID: "v2", Height: 720, FPS: 60}, {ID: "v3", Height: 1080, FPS: 30},
		{ID: "mp3", AudioOnly: true},
	}
	for q, want := range map[string]string{"best": "v3", "1080": "v3", "720": "v2", "480": "v0", "audio": "mp3"} {
		c, e := pickPlaylistChoice(cs, q)
		if e != nil || c.ID != want {
			t.Fatal(q, c.ID, e)
		}
	}
	c, _ := pickPlaylistChoice([]VideoChoice{{ID: "a", Height: 1080}, {ID: "b", Height: 720}}, "360")
	if c.ID != "b" {
		t.Fatal("smallest not used", c.ID)
	}
	if _, e := pickPlaylistChoice([]VideoChoice{{ID: "v", Height: 360}}, "audio"); e == nil {
		t.Fatal("audio without a stream")
	}
	if validPlaylistQuality("abc") || validPlaylistQuality("5") || !validPlaylistQuality("720") || !validPlaylistQuality("audio") {
		t.Fatal("quality validation")
	}
	if playlistNumberPrefix(0, 9) != "01 - " || playlistNumberPrefix(11, 120) != "012 - " {
		t.Fatal(playlistNumberPrefix(0, 9), playlistNumberPrefix(11, 120))
	}
}

const fakePlaylistTool = `#!/bin/sh
case "$*" in
*--flat-playlist*)
echo '{"_type":"playlist","title":"My: List","entries":[{"title":"One","url":"https://example.test/v1"},{"title":"Two","url":"https://example.test/v2"},{"title":"[Deleted video]","url":"https://example.test/v3"}]}'
;;
*https://example.test/v2*)
echo 'broken'
;;
*)
echo '{"title":"Video One","formats":[{"format_id":"a1","url":"https://example.test/a","ext":"m4a","vcodec":"none","acodec":"aac"},{"format_id":"v720","url":"https://example.test/v","ext":"mp4","height":720,"vcodec":"avc1","acodec":"none"},{"format_id":"v1080","url":"https://example.test/w","ext":"mp4","height":1080,"vcodec":"avc1","acodec":"none"}]}'
;;
esac
`

func TestPlaylistAddsChosenVideosInTheBackground(t *testing.T) {
	a := testApp(t)
	tools := t.TempDir()
	if e := os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(fakePlaylistTool), 0o700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	w := repairRequest(t, a, "playlist-info", map[string]interface{}{"URL": "https://example.test/list"})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var info struct {
		Title      string
		Inspection string
		Entries    []PlaylistEntry
	}
	json.Unmarshal(w.Body.Bytes(), &info)
	if len(info.Entries) != 3 || !info.Entries[2].Unavailable || info.Inspection == "" {
		t.Fatal(w.Body.String())
	}
	dest := filepath.Join(t.TempDir(), "out")
	// An unavailable video, a wrong index and an unknown token are refused.
	for _, bad := range []map[string]interface{}{
		{"Inspection": info.Inspection, "Folder": dest, "Items": []map[string]interface{}{{"Index": 2, "Quality": "best"}}},
		{"Inspection": info.Inspection, "Folder": dest, "Items": []map[string]interface{}{{"Index": 9, "Quality": "best"}}},
		{"Inspection": info.Inspection, "Folder": dest, "Items": []map[string]interface{}{{"Index": 0, "Quality": "x"}}},
		{"Inspection": "nope", "Folder": dest, "Items": []map[string]interface{}{{"Index": 0, "Quality": "best"}}},
		{"Inspection": info.Inspection, "Folder": "relative", "Items": []map[string]interface{}{{"Index": 0, "Quality": "best"}}},
	} {
		if w := repairRequest(t, a, "playlist-add", bad); w.Code != 400 {
			t.Fatal("accepted", bad)
		}
	}
	w = repairRequest(t, a, "playlist-add", map[string]interface{}{"Inspection": info.Inspection, "Folder": dest, "Subfolder": true, "Number": true, "Start": false,
		"Items": []map[string]interface{}{{"Index": 0, "Quality": "720"}, {"Index": 1, "Quality": "audio"}}})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var st PlaylistRun
	for i := 0; i < 100; i++ {
		w = repairRequest(t, a, "playlist-status", map[string]interface{}{})
		json.Unmarshal(w.Body.Bytes(), &st)
		if !st.Running && st.Done == 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st.Running || st.Added != 1 || len(st.Failed) != 1 || st.Failed[0].Title != "Two" {
		t.Fatalf("%+v", st)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var j *Job
	for _, x := range a.state.Jobs {
		if x.Source == "yt-dlp playlist" {
			j = x
		}
	}
	if j == nil || j.VideoHeight != 720 || j.Status != "queued" || j.Decision != "accepted" || !strings.HasSuffix(j.Folder, filepath.Join("out", "My_ List")) || j.VideoName != "01 - Video One" {
		t.Fatalf("%+v", j)
	}
	if len(a.state.RecentFolders) == 0 || a.state.RecentFolders[0] != dest {
		t.Fatal("recent folders", a.state.RecentFolders)
	}
	if q := a.queueByID("main"); q.Running {
		t.Fatal("Add to queue must not start the queue")
	}
}
