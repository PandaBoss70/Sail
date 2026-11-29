package main

import "testing"

func TestManagedToolSelectionSetFollowsStreamGate(t *testing.T) {
	base := map[string]string{"yt-dlp": "", "deno": "", "ffmpeg": ""}
	four := map[string]string{"yt-dlp": "", "deno": "", "ffmpeg": "", "m3u8dl": ""}
	cases := []struct {
		name   string
		sel    map[string]string
		stream bool
		ok     bool
	}{
		{"off, three", base, false, true},
		{"off, four refused", four, false, false},
		{"on, four", four, true, true},
		{"on, three refused", base, true, false},
		{"unknown group", map[string]string{"yt-dlp": "", "deno": "", "evil": ""}, false, false},
		{"unknown group on", map[string]string{"yt-dlp": "", "deno": "", "ffmpeg": "", "evil": ""}, true, false},
		{"missing base tool", map[string]string{"yt-dlp": "", "deno": "", "m3u8dl": ""}, true, false},
		{"unstable tag", map[string]string{"yt-dlp": "nightly", "deno": "", "ffmpeg": ""}, false, false},
		{"pinned stream tag", map[string]string{"yt-dlp": "", "deno": "", "ffmpeg": "", "m3u8dl": "v0.6.0-beta"}, true, true},
		{"bad stream tag", map[string]string{"yt-dlp": "", "deno": "", "ffmpeg": "", "m3u8dl": "latest"}, true, false},
	}
	for _, c := range cases {
		if e := validateManagedToolSelection(c.sel, c.stream); (e == nil) != c.ok {
			t.Fatal(c.name, e)
		}
	}
}
