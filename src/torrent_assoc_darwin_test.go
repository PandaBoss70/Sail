//go:build darwin

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMacAssocGetSetStates(t *testing.T) {
	var buf bytes.Buffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	m := &macAssoc{}
	if st, _ := m.Get("/x"); st != "off" {
		t.Fatalf("no report yet: %q", st)
	}
	for _, c := range []struct{ magnet, torrent, want string }{
		{"sail", "sail", "on"}, {"sail", "other", "other"}, {"other", "none", "other"}, {"none", "none", "off"}, {"sail", "none", "off"},
	} {
		m.report(c.magnet, c.torrent)
		if st, e := m.Get("/x"); e != nil || st != c.want {
			t.Fatalf("%s/%s: %q %v want %q", c.magnet, c.torrent, st, e, c.want)
		}
	}
	m.report("none", "none")
	if e := m.Set("/Applications/Sail.app/Contents/MacOS/saildownloads", true); e != nil {
		t.Fatal(e)
	}
	if buf.String() != "@sail-host {\"op\":\"assoc\",\"on\":true}\n" {
		t.Fatalf("emitted %q", buf.String())
	}
	if st, _ := m.Get("/x"); st != "on" || !m.Pending() {
		t.Fatalf("pending on: %q %v", st, m.Pending())
	}
	m.report("other", "other") // the user refused, or another app kept the links
	if st, _ := m.Get("/x"); st != "other" || m.Pending() {
		t.Fatalf("after report: %q %v", st, m.Pending())
	}
	buf.Reset()
	m.report("sail", "sail")
	m.Set("/x", false)
	if buf.String() != "@sail-host {\"op\":\"assoc\",\"on\":false}\n" {
		t.Fatalf("emitted %q", buf.String())
	}
	if st, _ := m.Get("/x"); st != "off" {
		t.Fatalf("pending off: %q", st)
	}
	m.report("none", "none")
	if st, _ := m.Get("/x"); st != "off" {
		t.Fatalf("%q", st)
	}
}

// Running bare (no host app) there is no one to set the default handler, so the switch is hidden.
func TestMacAssocOnlyUnderHost(t *testing.T) {
	t.Setenv("SAIL_HOST", "")
	a := testApp(t)
	if v := a.assocView(); v["available"] != false {
		t.Fatalf("bare engine: %v", v)
	}
	t.Setenv("SAIL_HOST", "mac")
	var buf bytes.Buffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	hostAssocReport("sail", "sail")
	defer hostAssocReport("none", "none")
	if v := a.assocView(); v["available"] != true || v["state"] != "on" {
		t.Fatalf("host: %v", v)
	}
	a.assocExePath = "/Applications/Sail.app/Contents/MacOS/saildownloads"
	if e := a.assocSet(false); e != nil {
		t.Fatal(e)
	}
	if v := a.assocView(); v["state"] != "off" || v["pending"] != true {
		t.Fatalf("pending view: %v", v)
	}
	if !strings.Contains(buf.String(), `"op":"assoc"`) {
		t.Fatalf("no op: %q", buf.String())
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("host gone") }

func TestMacAssocEmitErrorClearsPending(t *testing.T) {
	old := hostOut
	hostOut = failWriter{}
	defer func() { hostOut = old }()
	m := &macAssoc{}
	m.report("none", "none")
	if e := m.Set("/x", true); e == nil {
		t.Fatal("emit error not returned")
	}
	if st, _ := m.Get("/x"); st != "off" || m.Pending() {
		t.Fatalf("after failed emit: %q pending %v", st, m.Pending())
	}
}

func TestMacAssocPendingExpires(t *testing.T) {
	var buf bytes.Buffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	now := time.Unix(1000, 0)
	m := &macAssoc{now: func() time.Time { return now }}
	m.report("other", "none")
	m.Set("/x", true)
	// The host may take up to 60 s for each of its two steps: the change stays shown for longer than both.
	if assocPendingFor < 120*time.Second {
		t.Fatalf("assocPendingFor %v is shorter than the host's two 60 s steps", assocPendingFor)
	}
	now = now.Add(120 * time.Second)
	if st, _ := m.Get("/x"); st != "on" || !m.Pending() {
		t.Fatalf("still fresh after 120 s: %q %v", st, m.Pending())
	}
	now = now.Add(assocPendingFor - 120*time.Second - time.Second)
	if st, _ := m.Get("/x"); st != "on" || !m.Pending() {
		t.Fatalf("still fresh: %q %v", st, m.Pending())
	}
	now = now.Add(time.Second)
	if st, _ := m.Get("/x"); st != "other" || m.Pending() {
		t.Fatalf("expired: %q %v", st, m.Pending())
	}
}
