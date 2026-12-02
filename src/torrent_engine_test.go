package main

import "testing"

func TestSafeTorrentPath(t *testing.T) {
	for _, bad := range []string{"../x", "a/../../x", "/etc/x", "", `..\x`} {
		if _, err := safeTorrentPath("/base", bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := safeTorrentPath("/base", "a/b.mkv"); err != nil {
		t.Error(err)
	}
}

func TestEngineLazyAndLimits(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir()}
	if e.client != nil || len(e.List()) != 0 {
		t.Fatal("engine must not start before an add")
	}
	if _, err := e.AddFile(make([]byte, maxTorrentFileBytes+1)); err == nil {
		t.Fatal("oversize accepted")
	}
	if _, err := e.AddFile([]byte("not a torrent")); err == nil {
		t.Fatal("garbage accepted")
	}
	if e.client != nil {
		t.Fatal("failed add started engine")
	}
}
