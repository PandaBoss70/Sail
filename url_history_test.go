package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestManualURLHistoryOnlyAcceptedManualAndReload(t *testing.T) {
	for _, action := range []string{"queue", "schedule", "start", "cancel", "browser"} {
		t.Run(action, func(t *testing.T) {
			a := testApp(t)
			a.state.ManualURLHistoryEnabled = true
			w0 := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/file.zip", "Name": "file.zip"})
			if w0.Code != 200 {
				t.Fatal(w0.Body.String())
			}
			j := a.state.Jobs[len(a.state.Jobs)-1]
			if len(a.state.ManualURLHistory) != 0 {
				t.Fatal("pending added history")
			}
			w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": action, "Folder": t.TempDir(), "Name": "file.zip", "QueueID": "main", "ScheduledAt": time.Now().Add(time.Hour).Unix()})
			if w.Code != 200 {
				t.Fatal(w.Body.String())
			}
			wanted := action == "queue" || action == "schedule" || action == "start"
			if (len(a.state.ManualURLHistory) == 1) != wanted {
				t.Fatal(action, a.state.ManualURLHistory)
			}
			b, e := newApp(a.dir)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(b.state.ManualURLHistory, a.state.ManualURLHistory) {
				t.Fatal("reload changed history")
			}
		})
	}
	a := testApp(t)
	a.state.ManualURLHistoryEnabled = true
	for _, j := range []*Job{{URL: "https://example.com/browser", Source: "Browser handoff", RequestID: "browser-1"}, {URL: "https://example.com/video", Source: "Sail direct", IsVideo: true}, {URL: "https://example.com/batch", Source: "Sail direct", RequestID: "batch-1"}, {URL: "https://u:p@example.com/private", Source: "Sail direct"}} {
		a.rememberManualURL(j)
	}
	if len(a.state.ManualURLHistory) != 0 {
		t.Fatal(a.state.ManualURLHistory)
	}
}
func TestManualURLHistoryBoundDeduplicateAndDefaultOff(t *testing.T) {
	a := testApp(t)
	a.rememberManualURL(&Job{Source: "Sail direct", URL: "https://example.com/off"})
	if len(a.state.ManualURLHistory) != 0 {
		t.Fatal("default on")
	}
	a.state.ManualURLHistoryEnabled = true
	for i := 0; i < 70; i++ {
		a.rememberManualURL(&Job{Source: "Sail direct", URL: fmt.Sprintf("https://example.com/%d", i)})
	}
	if len(a.state.ManualURLHistory) != 50 || a.state.ManualURLHistory[0] != "https://example.com/69" {
		t.Fatal(a.state.ManualURLHistory)
	}
	a.rememberManualURL(&Job{Source: "Sail direct", URL: "https://example.com/40"})
	if len(a.state.ManualURLHistory) != 50 || a.state.ManualURLHistory[0] != "https://example.com/40" {
		t.Fatal(a.state.ManualURLHistory)
	}
	seen := map[string]bool{}
	for _, v := range a.state.ManualURLHistory {
		if seen[v] {
			t.Fatal("duplicate")
		}
		seen[v] = true
	}
}
func TestManualURLHistoryCASClearDisableAndRollback(t *testing.T) {
	a := testApp(t)
	token := a.settingsTokens()["manual-url-history"]
	w := repairRequest(t, a, "manual-url-history", map[string]interface{}{"ManualURLHistoryEnabled": true, "ExpectedSettingsToken": token})
	if w.Code != 200 || !a.state.ManualURLHistoryEnabled {
		t.Fatal(w.Body.String())
	}
	a.rememberManualURL(&Job{Source: "Sail direct", URL: "https://example.com/a"})
	token = a.settingsTokens()["manual-url-history"]
	for _, bad := range []string{"", "stale"} {
		w = repairRequest(t, a, "manual-url-history", map[string]interface{}{"ClearURLHistory": true, "ExpectedSettingsToken": bad})
		if w.Code < 400 || len(a.state.ManualURLHistory) != 1 {
			t.Fatal("stale clear mutated")
		}
	}
	w = repairRequest(t, a, "manual-url-history", map[string]interface{}{"ClearURLHistory": true, "ManualURLHistoryEnabled": true, "ExpectedSettingsToken": token})
	if w.Code != 200 || len(a.state.ManualURLHistory) != 0 {
		t.Fatal(w.Body.String())
	}
	a.rememberManualURL(&Job{Source: "Sail direct", URL: "https://example.com/a"})
	old := append([]string{}, a.state.ManualURLHistory...)
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if a.saveManualURLHistory(false, true) == nil || !a.state.ManualURLHistoryEnabled || !reflect.DeepEqual(old, a.state.ManualURLHistory) {
		t.Fatal("save failure did not roll back")
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
	if e := a.saveManualURLHistory(false, false); e != nil || len(a.state.ManualURLHistory) != 0 {
		t.Fatal(e)
	}
}
func TestManualURLHistoryDecisionSaveRollback(t *testing.T) {
	a := testApp(t)
	a.state.ManualURLHistoryEnabled = true
	a.state.ManualURLHistory = []string{"https://example.com/old"}
	j := prepareTest(t, a, "file.zip")
	j.Source = "Sail direct"
	j.RequestID = ""
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Folder": t.TempDir(), "Name": "file.zip", "QueueID": "main"})
	if w.Code < 400 || j.Status != "pending" || len(a.state.ManualURLHistory) != 1 || a.state.ManualURLHistory[0] != "https://example.com/old" {
		t.Fatal("decision save rollback failed", w.Body.String(), a.state.ManualURLHistory)
	}
}

func TestManualURLHistoryInvalidAndFailedReviewExcluded(t *testing.T) {
	a := testApp(t)
	a.state.ManualURLHistoryEnabled = true
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/file.zip"})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[len(a.state.Jobs)-1]
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Folder": "relative", "Name": "file.zip", "QueueID": "main"})
	if w.Code < 400 || len(a.state.ManualURLHistory) != 0 {
		t.Fatal("failed review added history")
	}
	a.state.ManualURLHistory = []string{"https://example.test/a", "https://u:p@example.test/private", "https://example.test/a", "bad"}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil || !reflect.DeepEqual(b.state.ManualURLHistory, []string{"https://example.test/a"}) {
		t.Fatal(e, b.state.ManualURLHistory)
	}
}
