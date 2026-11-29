package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsAllValidationBeforeMutation(t *testing.T) {
	a := testApp(t)
	old := a.state.Folder
	next := filepath.Join(a.dir, "should-not-be-created")
	yes := true
	if a.applySettings(next, 0, 33, &yes, &yes) == nil {
		t.Fatal("invalid accepted")
	}
	if a.state.Folder != old || a.state.HideCompletion {
		t.Fatal("partial mutation")
	}
	if _, e := os.Stat(next); !os.IsNotExist(e) {
		t.Fatal("invalid request created directory")
	}
}
func TestPresentationDefaultsPersistenceAndJobIsolation(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "pending", Status: "pending", Folder: "unchanged", ScheduledAt: 12345}
	a.state.Jobs = []*Job{j}
	if a.state.HideProgressOnStart || a.state.HideCompletion {
		t.Fatal("defaults changed")
	}
	yes := true
	if e := a.applySettings(a.state.Folder, 0, 4, &yes, &yes); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if !b.state.HideCompletion || !b.state.HideProgressOnStart || j.Status != "pending" || j.Folder != "unchanged" || j.ScheduledAt != 12345 {
		t.Fatal("presentation changed work")
	}
}
func TestSettingsSaveFailureRollback(t *testing.T) {
	a := testApp(t)
	old := a.state.Folder
	oldQueueFolder := a.state.Queues[0].Folder
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	yes := true
	if a.applySettings(filepath.Join(a.dir, "new-output"), 4096, 8, &yes, &yes) == nil {
		t.Fatal("save did not fail")
	}
	if a.state.Folder != old || a.state.Queues[0].Folder != oldQueueFolder || a.state.Limit != 0 || a.state.MaxConnections != 4 || a.state.HideCompletion {
		t.Fatalf("failed save leaked settings: folder=%s old=%s queue=%s limit=%d connections=%d hidden=%t", a.state.Folder, old, a.state.Queues[0].Folder, a.state.Limit, a.state.MaxConnections, a.state.HideCompletion)
	}
}
func TestSettingsRulesAtomicCombined(t *testing.T) {
	a := testApp(t)
	old := a.state.MaxConnections
	yes := true
	if e := a.applySettings(a.state.Folder, 1234, 8, &yes, &yes, []ConnectionRule{{Host: "bad/path", Connections: 3}}); e == nil || a.state.MaxConnections != old || a.state.HideCompletion {
		t.Fatal("invalid rule leaked other settings")
	}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if e := a.applySettings(a.state.Folder, 1234, 8, &yes, &yes, []ConnectionRule{{Host: "example.com", Connections: 3}}); e == nil || a.state.MaxConnections != old || len(a.state.ConnectionRules) != 0 {
		t.Fatal("combined save failed atomicity")
	}
}
func TestSettingsLanguageAtomicRollback(t *testing.T) {
	a := testApp(t)
	old := a.state.Language
	yes := true
	if e := a.applySettingsWithLanguage("ar", a.state.Folder, 1234, 33, &yes, &yes, nil); e == nil || a.state.Language != old {
		t.Fatal("invalid settings changed language")
	}
	if e := a.applySettingsWithLanguage("ar", a.state.Folder, 0, 4, &yes, &yes, nil); e != nil || a.state.Language != "ar" {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil || b.state.Language != "ar" {
		t.Fatal(e)
	}
}
