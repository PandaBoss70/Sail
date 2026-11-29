package main

import (
	"path/filepath"
	"testing"
)

func TestZZSettingsOmittedRulesClear(t *testing.T) {
	a := testApp(t)
	if e := a.setConnectionRules([]ConnectionRule{{Host: "example.com", Connections: 3}}); e != nil {
		t.Fatal(e)
	}
	f := a.state.Folder
	no := false
	// what main.go passes when a client posts settings without ConnectionRules
	var omitted []ConnectionRule
	if e := a.applySettings(f, 0, 4, &no, &no, omitted); e != nil {
		t.Fatal(e)
	}
	if len(a.state.ConnectionRules) != 1 {
		t.Fatal("omitted rules cleared")
	}
}
func TestZZSettingsBadFolderKeepsRules(t *testing.T) {
	a := testApp(t)
	a.setConnectionRules([]ConnectionRule{{Host: "example.com", Connections: 3}})
	yes := true
	lim := a.state.Limit
	if e := a.applySettings("relative/path", 555, 9, &yes, &yes, []ConnectionRule{{Host: "other.com", Connections: 2}}); e == nil || len(a.state.ConnectionRules) != 1 || a.state.ConnectionRules[0].Host != "example.com" || a.state.Limit != lim || a.state.MaxConnections == 9 {
		t.Fatal("bad folder leaked", e)
	}
	if e := a.applySettings(a.state.Folder, 555, 99, &yes, &yes, []ConnectionRule{{Host: "other.com", Connections: 2}}); e == nil || a.state.ConnectionRules[0].Host != "example.com" {
		t.Fatal("bad connections leaked")
	}
	if e := a.applySettings(a.state.Folder, -1, 4, &yes, &yes, []ConnectionRule{{Host: "other.com", Connections: 2}}); e == nil || a.state.ConnectionRules[0].Host != "example.com" {
		t.Fatal("bad limit leaked")
	}
	// success path normalizes & persists across restart
	if e := a.applySettings(a.state.Folder, 2048, 5, &yes, &yes, []ConnectionRule{{Host: " Other.COM. ", Connections: 2}, {Host: "*.cdn.test", Connections: 3}}); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Log("persisted:", b.state.ConnectionRules, b.state.Limit, b.state.MaxConnections, b.state.HideCompletion)
	// duplicates
	if e := a.applySettings(a.state.Folder, 2048, 5, &yes, &yes, []ConnectionRule{{Host: "a.com", Connections: 2}, {Host: "A.com", Connections: 3}}); e == nil {
		t.Log("duplicate hosts accepted")
	} else {
		t.Log("dup err:", e)
	}
	_ = filepath.Join
}
func TestZZDefaultsMatchNewApp(t *testing.T) {
	a := testApp(t)
	t.Log("newApp defaults: folder", a.state.Folder, "limit", a.state.Limit, "conn", a.state.MaxConnections, "hideP", a.state.HideProgressOnStart, "hideC", a.state.HideCompletion, "rules", len(a.state.ConnectionRules))
}
