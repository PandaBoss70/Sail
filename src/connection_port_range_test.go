package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func holdPorts(t *testing.T, from, to int) []net.Listener {
	var held []net.Listener
	for p := from; p <= to; p++ {
		l, e := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p))
		if e != nil {
			t.Skip("port block already in use on this machine:", p)
		}
		held = append(held, l)
	}
	t.Cleanup(func() {
		for _, l := range held {
			l.Close()
		}
	})
	return held
}

func TestFirstRunTakesFirstFreePortOfBlock(t *testing.T) {
	dir := t.TempDir()
	ln, token, info, e := listenWithSavedConnection(dir, func() string { return strings.Repeat("a", 48) })
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	if info.Port < portRangeFirst || info.Port > portRangeLast || info.OutOfRange || info.Moved || info.portNotice() != nil {
		t.Fatalf("unexpected %+v", info)
	}
	if token != strings.Repeat("a", 48) || loadSavedConnection(dir).Port != info.Port {
		t.Fatal("token or port not saved")
	}
}

func TestBusySavedPortMovesIntoBlockAndSaysSo(t *testing.T) {
	dir := t.TempDir()
	busy, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer busy.Close()
	old := busy.Addr().(*net.TCPAddr).Port
	saveConnection(dir, savedConnection{Token: strings.Repeat("b", 48), Port: old})
	ln, token, info, e := listenWithSavedConnection(dir, func() string { return "unused" })
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	if token != strings.Repeat("b", 48) {
		t.Fatal("token must stay the same so the extension keeps its secret")
	}
	if !info.Moved || info.OutOfRange || info.SavedPort != old {
		t.Fatalf("unexpected %+v", info)
	}
	n := info.portNotice()
	if n == nil || n["kind"] != "moved" || n["port"] != info.Port || n["old"] != old {
		t.Fatalf("notice %v", n)
	}
	if loadSavedConnection(dir).Port != info.Port {
		t.Fatal("new port not saved")
	}
}

func TestFreeSavedPortOutsideBlockIsKeptWithoutNotice(t *testing.T) {
	dir := t.TempDir()
	probe, _ := net.Listen("tcp4", "127.0.0.1:0")
	old := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	saveConnection(dir, savedConnection{Token: strings.Repeat("c", 48), Port: old})
	ln, _, info, e := listenWithSavedConnection(dir, func() string { return "unused" })
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	if info.Port != old || info.Moved || info.portNotice() != nil {
		t.Fatalf("a free saved port must be reused quietly: %+v", info)
	}
}

func TestFullBlockFallsBackToAnyPortAndTellsTheUserToCopyTheLink(t *testing.T) {
	holdPorts(t, portRangeFirst, portRangeLast)
	dir := t.TempDir()
	ln, _, info, e := listenWithSavedConnection(dir, func() string { return strings.Repeat("d", 48) })
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	if !info.OutOfRange {
		t.Fatalf("expected a port outside the block: %+v", info)
	}
	n := info.portNotice()
	if n == nil || n["kind"] != "outside" {
		t.Fatalf("notice %v", n)
	}
}

func TestHelloRevealsOnlyAFingerprintAndOnlyToTheExtension(t *testing.T) {
	a := &App{token: strings.Repeat("e", 48), host: "127.0.0.1:47720"}
	do := func(origin, xsail string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:47720/sail-hello", nil)
		r.Host = "127.0.0.1:47720"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if xsail != "" {
			r.Header.Set("X-Sail", xsail)
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	w := do("chrome-extension://abcdefgh", "1")
	if w.Code != 200 || !strings.Contains(w.Body.String(), linkFingerprint(a.token)) || strings.Contains(w.Body.String(), a.token) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "chrome-extension://abcdefgh" {
		t.Fatal("extension origin must be allowed to read the reply")
	}
	for _, c := range [][2]string{{"", "1"}, {"https://evil.test", "1"}, {"chrome-extension://abcdefgh", ""}} {
		if w := do(c[0], c[1]); w.Code != http.StatusNotFound {
			t.Fatalf("origin %q xsail %q got %d", c[0], c[1], w.Code)
		}
	}
	if linkFingerprint(a.token) == linkFingerprint(strings.Repeat("f", 48)) {
		t.Fatal("fingerprints must differ per token")
	}
}

// The background worker must look for Sail again when the saved link is refused (the port may now belong to
// something else), and a refused reply must never count as a live connection.
func TestExtensionRetriesAfterARefusedLink(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	if out, e := exec.Command(node, "extension_api_test.cjs").CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}

func TestExtensionRediscoveryFindsSailOnAnotherPort(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	if out, e := exec.Command(node, "extension_rediscover_test.cjs").CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	_ = os.Stdout
}
