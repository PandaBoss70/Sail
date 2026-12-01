package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeRun struct {
	val     string
	has     bool
	getErr  error
	setErr  error
	noApply bool
	sets    int
}

func (f *fakeRun) Get() (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	if !f.has {
		return "off", nil
	}
	if startupStateOf(f.val, `C:\Program Files\Sail\Sail.exe`) == "on" {
		return "on", nil
	}
	return "other", nil
}
func (f *fakeRun) Raw() (string, error) { return f.val, nil }
func (f *fakeRun) Set(c string, on bool) error {
	f.sets++
	if f.setErr != nil {
		return f.setErr
	}
	if f.noApply {
		return nil
	}
	f.has, f.val = on, c
	if !on {
		f.val = ""
	}
	return nil
}

func startupApp(t *testing.T) (*App, *fakeRun) {
	a := testApp(t)
	f := &fakeRun{}
	a.startupBackend = f
	a.startupExePath = `C:\Program Files\Sail\Sail.exe`
	return a, f
}

func startupCall(a *App, origin string, on bool, token string) int {
	b, _ := json.Marshal(map[string]interface{}{"StartupOn": on, "ExpectedSettingsToken": token})
	r := httptest.NewRequest("POST", "http://"+a.host+"/abc/startup-set", bytes.NewReader(b))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	a.handler(w, r)
	return w.Code
}

func TestStartupCommand(t *testing.T) {
	c, e := startupCommand(`C:\Program Files\Sail\Sail.exe`)
	if e != nil || c != `"C:\Program Files\Sail\Sail.exe" --sail-startup` {
		t.Fatal(c, e)
	}
	for _, bad := range []string{"", "sail.exe", `rel\sail.exe`, `C:\a"b\s.exe`, `C:\%APPDATA%\s.exe`, "C:\\a\nb\\s.exe", `\\server\share\s.exe`, "C:\\a\x00.exe"} {
		if _, e := startupCommand(bad); e == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, e := startupCommand(`\\?\C:\Sail\Sail.exe`); e == nil {
		t.Error("extended-length path accepted; Run key use is not validated")
	}
}

func TestStartupNeverChangesUnlessAsked(t *testing.T) {
	a, f := startupApp(t)
	a.mu.Lock()
	v := a.startupView()
	_ = a.syncSafeState()
	a.mu.Unlock()
	if f.sets != 0 || v["available"] != true || v["state"] != "off" {
		t.Fatal("view must be read-only", f.sets, v)
	}
}

func TestStartupOnOffRoundTrip(t *testing.T) {
	a, f := startupApp(t)
	if c := startupCall(a, "http://"+a.host, true, a.settingsTokens()["startup-set"]); c != 200 {
		t.Fatal("on", c)
	}
	if !f.has || f.val != `"C:\Program Files\Sail\Sail.exe" --sail-startup` || a.startupView()["state"] != "on" {
		t.Fatal("not written", f.val)
	}
	if c := startupCall(a, "http://"+a.host, false, a.settingsTokens()["startup-set"]); c != 200 || f.has {
		t.Fatal("off", c, f.has)
	}
}

func TestStartupRefusals(t *testing.T) {
	a, f := startupApp(t)
	tok := a.settingsTokens()["startup-set"]
	if c := startupCall(a, "chrome-extension://x", true, tok); c != 403 || f.sets != 0 {
		t.Error("extension origin", c)
	}
	if c := startupCall(a, "https://evil.example", true, tok); c != 403 || f.sets != 0 {
		t.Error("foreign origin", c)
	}
	if c := startupCall(a, "http://"+a.host, true, ""); c != 409 || f.sets != 0 {
		t.Error("missing token", c)
	}
	if c := startupCall(a, "http://"+a.host, true, "stale"); c != 409 || f.sets != 0 {
		t.Error("stale token", c)
	}
	// token goes stale when another window changes the registry
	f.has, f.val = true, "other.exe"
	if c := startupCall(a, "http://"+a.host, true, tok); c != 409 || f.val != "other.exe" {
		t.Error("changed elsewhere", c, f.val)
	}
}

func TestStartupOtherEntryReplacedOnlyOnRequest(t *testing.T) {
	a, f := startupApp(t)
	f.has, f.val = true, `"D:\old\Sail.exe" --sail-startup`
	if v := a.startupView(); v["state"] != "other" || v["available"] != true {
		t.Fatal(v)
	}
	if f.sets != 0 {
		t.Fatal("touched")
	}
	if c := startupCall(a, "http://"+a.host, true, a.settingsTokens()["startup-set"]); c != 200 || a.startupView()["state"] != "on" {
		t.Fatal("replace", c)
	}
}

func TestStartupPortableAndUnavailable(t *testing.T) {
	a, f := startupApp(t)
	a.startupBackend = nil
	if v := a.startupView(); v["available"] != false {
		t.Fatal("no backend must be unavailable", v)
	}
	if e := a.saveStartup(true, false); e == nil {
		t.Fatal("saved without backend")
	}
	a.startupBackend = f
	f.getErr = errors.New("denied")
	if v := a.startupView(); v["available"] != false || v["reason"] != "unreadable" {
		t.Fatal(v)
	}
	f.getErr = nil
	a.startupExePath = `relative.exe`
	if v := a.startupView(); v["available"] != false || v["reason"] != "path" {
		t.Fatal(v)
	}
	if e := a.saveStartup(true, false); e == nil || f.sets != 0 {
		t.Fatal("bad path written", e)
	}
}

func TestStartupSetFailureAndVerification(t *testing.T) {
	a, f := startupApp(t)
	f.setErr = errors.New("access denied C:\\secret")
	e := a.saveStartup(true, false)
	if e == nil || strings.Contains(e.Error(), "secret") {
		t.Fatal("error must be generic", e)
	}
	f.setErr, f.noApply = nil, true
	if e := a.saveStartup(true, false); e == nil {
		t.Fatal("unverified write reported as success")
	}
}

func TestStartupDefaultBuildHasNoBackendOffWindows(t *testing.T) {
	a := testApp(t)
	if platformStartup == nil && a.startupView()["available"] != false {
		t.Fatal("must be unavailable without a Run key")
	}
}

func TestStartupOffNeverDeletesAnotherEntry(t *testing.T) {
	a, f := startupApp(t)
	f.has, f.val = true, `"D:\other\Sail.exe" --sail-startup`
	if c := startupCall(a, "http://"+a.host, false, a.settingsTokens()["startup-set"]); c == 200 || !f.has || f.val != `"D:\other\Sail.exe" --sail-startup` || f.sets != 0 {
		t.Fatal("other copy's entry touched", c, f.sets)
	}
	f.getErr = errors.New("denied")
	if e := a.saveStartup(false, false); e == nil || f.sets != 0 {
		t.Fatal("off with unreadable key wrote", e)
	}
}

func TestStartupApprovedFlags(t *testing.T) {
	for _, c := range []struct {
		b    []byte
		want bool
	}{{nil, false}, {[]byte{}, false}, {[]byte{2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, false}, {[]byte{6, 0, 0, 0}, false},
		{[]byte{3, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}, true}, {[]byte{7, 0, 0, 0}, true}} {
		if got := startupApprovedDisabled(c.b); got != c.want {
			t.Errorf("%v: got %v want %v", c.b, got, c.want)
		}
	}
	v := startupApprovedEnabledValue()
	if len(v) != 12 || startupApprovedDisabled(v) {
		t.Errorf("enabled value wrong: %v", v)
	}
}
