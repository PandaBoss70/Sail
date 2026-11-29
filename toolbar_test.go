package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestToolbarValidationPersistenceTokenRollback(t *testing.T) {
	a := testApp(t)
	p := defaultDownloadToolbar()
	token := a.settingsTokens()["download-toolbar"]
	p.Size = "compact"
	p.Buttons[0], p.Buttons[2] = p.Buttons[2], p.Buttons[0]
	p.Buttons[0].Visible = false
	if e := a.saveDownloadToolbar(p); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil || b.downloadToolbar().Size != "compact" || b.downloadToolbar().Buttons[0].Key != "retryFailed" || b.downloadToolbar().Buttons[0].Visible {
		t.Fatal(e)
	}
	w := repairRequest(t, a, "download-toolbar", map[string]interface{}{"DownloadToolbar": defaultDownloadToolbar(), "ExpectedSettingsToken": token})
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
	for _, mutate := range []func(*DownloadToolbar){func(p *DownloadToolbar) { p.Size = "huge" }, func(p *DownloadToolbar) { p.Buttons = p.Buttons[:1] }, func(p *DownloadToolbar) { p.Buttons[0].Key = p.Buttons[1].Key }, func(p *DownloadToolbar) { p.Buttons[0].Key = "unknown" }} {
		bad := defaultDownloadToolbar()
		mutate(&bad)
		if e := a.saveDownloadToolbar(bad); e == nil || a.downloadToolbar().Size != "compact" {
			t.Fatal("invalid leaked")
		}
	}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if e := a.saveDownloadToolbar(defaultDownloadToolbar()); e == nil || a.downloadToolbar().Size != "compact" {
		t.Fatal("failed save leaked")
	}
}
