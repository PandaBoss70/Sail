package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Windows can send magnet links and .torrent files to Sail. The switch is off by default, writes only the current
// user's settings (no administrator) and is undone by turning it off.

type assocBackend interface {
	// Get is "off", "on" (the entries open this Sail.exe) or "other" (they exist but open another path).
	Get(exe string) (string, error)
	Set(exe string, on bool) error
}

// platformAssoc is nil where there is nothing to register.
var platformAssoc func() assocBackend

func assocCommand(exe string) string { return `"` + exe + `" "%1"` }

func (a *App) assocBk() assocBackend {
	if a.assocBackend != nil {
		return a.assocBackend
	}
	if platformAssoc != nil {
		return platformAssoc()
	}
	return nil
}

func (a *App) assocExe() string {
	if a.assocExePath != "" {
		return a.assocExePath
	}
	e, _ := os.Executable()
	return e
}

func (a *App) assocView() map[string]interface{} {
	bk := a.assocBk()
	if bk == nil {
		return map[string]interface{}{"available": false, "state": "off"}
	}
	st, e := bk.Get(a.assocExe())
	if e != nil {
		return map[string]interface{}{"available": false, "state": "off"}
	}
	v := map[string]interface{}{"available": true, "state": st}
	if p, ok := bk.(interface{ Pending() bool }); ok && p.Pending() {
		v["pending"] = true // a change was asked for and the system has not answered yet
	}
	return v
}

func (a *App) assocSet(on bool) error {
	bk := a.assocBk()
	if bk == nil {
		if runtime.GOOS == "windows" {
			return errors.New("Opening magnet links and .torrent files with Sail is only available on Windows.")
		}
		return errors.New("Opening magnet links and .torrent files with Sail is not available here.")
	}
	exe := a.assocExe()
	if strings.ContainsAny(exe, "\"\r\n") || !filepath.IsAbs(exe) {
		return errors.New("The program path cannot be used for this.")
	}
	return bk.Set(exe, on)
}

const maxLinkTorrentBytes = 10 << 20

// torrentLink is a magnet link or a .torrent file given to Sail on the command line.
type torrentLink struct {
	Magnet, TorrentB64 string
}

// torrentLinkFromArgs reads the one argument Windows passes for a magnet link or a .torrent file. Anything else is not a link.
func torrentLinkFromArgs(args []string) *torrentLink {
	if len(args) != 2 {
		return nil
	}
	arg := strings.TrimSpace(args[1])
	if len(arg) > 8192 || arg == "" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(arg), "magnet:?") {
		return &torrentLink{Magnet: arg}
	}
	if !strings.EqualFold(filepath.Ext(arg), ".torrent") || !filepath.IsAbs(arg) {
		return nil
	}
	st, e := os.Stat(arg)
	if e != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxLinkTorrentBytes {
		return nil
	}
	b, e := os.ReadFile(arg)
	if e != nil || len(b) > maxLinkTorrentBytes {
		return nil
	}
	return &torrentLink{TorrentB64: base64.StdEncoding.EncodeToString(b)}
}

// handOffTorrentLink gives the link to a Sail that is already running. It reports whether that Sail took it.
func handOffTorrentLink(dataDir string, l *torrentLink) bool {
	c := loadSavedConnection(dataDir)
	if c.Port == 0 || c.Token == "" {
		return false
	}
	body, _ := json.Marshal(map[string]string{"Action": "open-link", "Magnet": l.Magnet, "TorrentB64": l.TorrentB64})
	url := "http://127.0.0.1:" + strconv.Itoa(c.Port) + "/" + c.Token + "/torrents"
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, ResponseHeaderTimeout: 10 * time.Second}, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// The other Sail may still be starting, so try for a few seconds.
	for i := 0; i < 10; i++ {
		req, e := http.NewRequest("POST", url, bytes.NewReader(body))
		if e != nil {
			return false
		}
		req.Header.Set("X-Sail", "1")
		req.Header.Set("Content-Type", "application/json")
		if r, e := client.Do(req); e == nil {
			io.Copy(io.Discard, io.LimitReader(r.Body, 4096))
			r.Body.Close()
			return r.StatusCode == 200
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// openLinkAtStart shows the Add window for a link this Sail was started with.
func (a *App) openLinkAtStart(l *torrentLink) {
	go func() {
		time.Sleep(1500 * time.Millisecond) // let the local server and the main window come up first
		a.queueTorrentAdd(l.Magnet, l.TorrentB64, true)
	}()
}
