package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type fakeAssoc struct {
	mu    sync.Mutex
	state string
	calls []string
}

func (f *fakeAssoc) Get(exe string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, nil
}
func (f *fakeAssoc) Set(exe string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, exe)
	if on {
		f.state = "on"
	} else {
		f.state = "off"
	}
	return nil
}

func TestTorrentLinkFromArgs(t *testing.T) {
	if l := torrentLinkFromArgs([]string{"sail.exe", "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}); l == nil || l.Magnet == "" {
		t.Fatal("magnet not read")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.torrent")
	os.WriteFile(p, []byte("d4:infod4:name1:aee"), 0644)
	l := torrentLinkFromArgs([]string{"sail.exe", p})
	if l == nil {
		t.Fatal(".torrent not read")
	}
	if b, _ := base64.StdEncoding.DecodeString(l.TorrentB64); string(b) != "d4:infod4:name1:aee" {
		t.Fatal("content wrong")
	}
	big := filepath.Join(dir, "big.torrent")
	os.WriteFile(big, make([]byte, maxLinkTorrentBytes+1), 0644)
	txt := filepath.Join(dir, "a.txt")
	os.WriteFile(txt, []byte("x"), 0644)
	for _, args := range [][]string{{"sail.exe"}, {"sail.exe", "--x"}, {"sail.exe", "http://x"}, {"sail.exe", "a.torrent"}, {"sail.exe", big}, {"sail.exe", txt}, {"sail.exe", filepath.Join(dir, "none.torrent")}, {"sail.exe", p, p}} {
		if torrentLinkFromArgs(args) != nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestAssocViewAndSet(t *testing.T) {
	a := testApp(t)
	if v := a.assocView(); v["available"] != false {
		t.Fatalf("unavailable expected without a backend: %v", v)
	}
	if a.assocSet(true) == nil {
		t.Fatal("set must fail without a backend")
	}
	f := &fakeAssoc{state: "off"}
	a.assocBackend = f
	exe := filepath.Join(t.TempDir(), "Sail.exe")
	a.assocExePath = exe
	if v := a.assocView(); v["available"] != true || v["state"] != "off" {
		t.Fatalf("view %v", v)
	}
	post := func(body string) int {
		w := httptest.NewRecorder()
		a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(body)))
		return w.Code
	}
	if post(`{"Action":"assoc-set","On":true}`) != 200 || f.state != "on" || f.calls[0] != exe {
		t.Fatalf("on failed: %v %v", f.state, f.calls)
	}
	if post(`{"Action":"assoc-set","On":false}`) != 200 || f.state != "off" {
		t.Fatal("off failed")
	}
	a.assocExePath = `rel"ative.exe`
	if a.assocSet(true) == nil {
		t.Fatal("bad path accepted")
	}
}

func TestHandOffTorrentLinkReachesRunningInstance(t *testing.T) {
	oldOpen := openTorrentAddWindow
	openTorrentAddWindow = func(a *App, id string) bool { return true }
	defer func() { openTorrentAddWindow = oldOpen }()
	a := testApp(t)
	a.token = strings.Repeat("ab", 24)
	srv := httptest.NewServer(http.HandlerFunc(a.handler))
	defer srv.Close()
	port := srv.Listener.Addr().(interface{ String() string }).String()
	i := strings.LastIndex(port, ":")
	a.host = port
	dir := t.TempDir()
	var p int
	for _, c := range port[i+1:] {
		p = p*10 + int(c-'0')
	}
	b, _ := json.Marshal(savedConnection{Token: a.token, Port: p})
	os.WriteFile(connectionFile(dir), b, 0600)
	if !handOffTorrentLink(dir, &torrentLink{Magnet: "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}) {
		t.Fatal("running instance did not take the link")
	}
	if handOffTorrentLink(t.TempDir(), &torrentLink{Magnet: "magnet:?xt=x"}) {
		t.Fatal("hand-off without a saved connection must fail")
	}
}
