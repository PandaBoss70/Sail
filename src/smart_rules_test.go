package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func ruleApp(t *testing.T) (*App, string, string) {
	t.Helper()
	a := testApp(t)
	docs := filepath.Join(t.TempDir(), "docs")
	big := filepath.Join(t.TempDir(), "big")
	a.state.Queues = append(a.state.Queues, &DownloadQueue{ID: "night", Name: "Night", Folder: a.state.Folder, Concurrent: 1, Running: true})
	return a, docs, big
}

func TestSmartRuleValidation(t *testing.T) {
	a, docs, _ := ruleApp(t)
	good := SmartRule{ID: "r1", Name: "PDFs", Enabled: true, Extensions: []string{".PDF", "doc"}, Folder: docs}
	if _, e := a.normalizeSmartRules([]SmartRule{good}); e != nil {
		t.Fatal(e)
	}
	bad := map[string]SmartRule{
		"no name":       {ID: "r", Enabled: true, Extensions: []string{"pdf"}, Folder: docs},
		"no condition":  {ID: "r", Name: "x", Enabled: true, Folder: docs},
		"no action":     {ID: "r", Name: "x", Enabled: true, Extensions: []string{"pdf"}},
		"relative path": {ID: "r", Name: "x", Enabled: true, Extensions: []string{"pdf"}, Folder: "rel/path"},
		"wild ext":      {ID: "r", Name: "x", Enabled: true, Extensions: []string{"p*f"}, Folder: docs},
		"missing queue": {ID: "r", Name: "x", Enabled: true, Extensions: []string{"pdf"}, QueueID: "nope"},
		"half window":   {ID: "r", Name: "x", Enabled: true, Extensions: []string{"pdf"}, StartFrom: "22:00"},
		"bad time":      {ID: "r", Name: "x", Enabled: true, Extensions: []string{"pdf"}, StartFrom: "25:00", StartTo: "06:00"},
		"same times":    {ID: "r", Name: "x", Enabled: true, Extensions: []string{"pdf"}, StartFrom: "06:00", StartTo: "06:00"},
		"size order":    {ID: "r", Name: "x", Enabled: true, LargerMB: 500, SmallerMB: 100, Folder: docs},
		"negative size": {ID: "r", Name: "x", Enabled: true, LargerMB: -1, Folder: docs},
	}
	for name, r := range bad {
		if _, e := a.normalizeSmartRules([]SmartRule{r}); e == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, e := a.normalizeSmartRules([]SmartRule{good, good}); e == nil {
		t.Error("duplicate ID accepted")
	}
	out, _ := a.normalizeSmartRules([]SmartRule{good})
	if len(out[0].Extensions) != 2 || out[0].Extensions[0] != "pdf" {
		t.Fatalf("extensions not normalised: %v", out[0].Extensions)
	}
}

func TestSmartRuleMatching(t *testing.T) {
	a, docs, big := ruleApp(t)
	a.state.SmartRules = []SmartRule{
		{ID: "off", Name: "Off", Enabled: false, Extensions: []string{"zip"}, Folder: docs},
		{ID: "bigzip", Name: "Big zips", Enabled: true, Extensions: []string{"zip"}, LargerMB: 100, Folder: big},
		{ID: "site", Name: "Example site", Enabled: true, Sites: []string{"*.example.com"}, Folder: docs},
		{ID: "small", Name: "Tiny", Enabled: true, SmallerMB: 1, QueueID: "night"},
	}
	mb := int64(1 << 20)
	cases := []struct {
		url, name string
		size      int64
		want      string
	}{
		{"https://h.test/a.zip", "a.zip", 200 * mb, "bigzip"},
		{"https://h.test/a.zip", "a.zip", 100 * mb, ""}, // not strictly above
		{"https://h.test/a.zip", "a.zip", -1, ""},       // size unknown never matches a size rule
		{"https://cdn.example.com/x.bin", "x.bin", -1, "site"},
		{"https://example.com/x.bin", "x.bin", -1, ""}, // *.example.com is subdomains only
		{"https://h.test/n.txt", "n.txt", mb / 2, "small"},
		{"https://h.test/n.txt", "n.txt", mb, ""},
	}
	for _, c := range cases {
		r := a.matchSmartRule(c.url, c.name, c.size)
		got := ""
		if r != nil {
			got = r.ID
		}
		if got != c.want {
			t.Errorf("%s %d: got %q want %q", c.url, c.size, got, c.want)
		}
	}
}

func TestSmartRuleWinsOverCategoryAndDefaultsAndIsRecorded(t *testing.T) {
	a, docs, _ := ruleApp(t)
	catFolder := filepath.Join(t.TempDir(), "cat")
	a.state.CategoriesEnabled = true
	a.state.Categories = []DownloadCategory{{ID: "c", Name: "Docs", Extensions: []string{"pdf"}, Folder: catFolder}}
	a.state.SmartRules = []SmartRule{{ID: "r1", Name: "PDFs to Night", Enabled: true, Extensions: []string{"pdf"}, Folder: docs, QueueID: "night"}}
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://h.test/paper.pdf", "Name": ""})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	if j.Folder != docs || j.QueueID != "night" || j.RuleID != "r1" || j.RuleName != "PDFs to Night" {
		t.Fatalf("rule not applied: folder=%q queue=%q rule=%q", j.Folder, j.QueueID, j.RuleName)
	}
	// A download that matches nothing keeps the normal defaults and carries no rule.
	w = repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://h.test/pic.png", "Name": ""})
	j2 := a.state.Jobs[1]
	if j2.RuleID != "" || j2.QueueID != "main" {
		t.Fatalf("unmatched download changed: %+v", j2)
	}
	// The record survives a restart (state saved and reloaded).
	raw, _ := json.Marshal(a.state.Jobs[0])
	var back Job
	json.Unmarshal(raw, &back)
	if back.RuleName != "PDFs to Night" {
		t.Fatal("rule name not saved with the job")
	}
}

func TestSmartRuleDisabledOrDeletedDoesNothing(t *testing.T) {
	a, docs, _ := ruleApp(t)
	a.state.SmartRules = []SmartRule{{ID: "r1", Name: "Zips", Enabled: false, Extensions: []string{"zip"}, Folder: docs}}
	repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://h.test/a.zip", "Name": ""})
	if a.state.Jobs[0].RuleID != "" || a.state.Jobs[0].Folder == docs {
		t.Fatal("disabled rule applied")
	}
	a.state.SmartRules = nil
	repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://h.test/b.zip", "Name": ""})
	if a.state.Jobs[1].RuleID != "" {
		t.Fatal("deleted rule applied")
	}
}

func TestSmartRulesSaveRoute(t *testing.T) {
	a, docs, _ := ruleApp(t)
	w := repairRequest(t, a, "smart-rules", map[string]interface{}{"SmartRules": []SmartRule{{ID: "r1", Name: "Zips", Enabled: true, Extensions: []string{"zip"}, Folder: docs}}})
	if w.Code != 200 || len(a.state.SmartRules) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = repairRequest(t, a, "smart-rules", map[string]interface{}{"SmartRules": []SmartRule{{ID: "r1", Name: "", Enabled: true, Extensions: []string{"zip"}, Folder: docs}}})
	if w.Code == 200 || len(a.state.SmartRules) != 1 {
		t.Fatal("invalid rule saved")
	}
	// Delete: saving an empty list removes them all and leaves everything else alone.
	w = repairRequest(t, a, "smart-rules", map[string]interface{}{"SmartRules": []SmartRule{}})
	if w.Code != 200 || len(a.state.SmartRules) != 0 {
		t.Fatal(w.Code)
	}
}

func TestSmartRuleStartWindow(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 6, h, m, 0, 0, time.Local) }
	// Overnight window 22:00 to 06:00.
	if _, wait := ruleStartWait("22:00", "06:00", at(23, 0)); wait {
		t.Error("23:00 is inside 22:00-06:00")
	}
	if _, wait := ruleStartWait("22:00", "06:00", at(2, 0)); wait {
		t.Error("02:00 is inside 22:00-06:00")
	}
	next, wait := ruleStartWait("22:00", "06:00", at(12, 0))
	if !wait || !next.Equal(at(22, 0)) {
		t.Errorf("12:00 should wait until 22:00 today, got %v %v", next, wait)
	}
	next, wait = ruleStartWait("09:00", "17:00", at(18, 0))
	if !wait || !next.Equal(at(9, 0).AddDate(0, 0, 1)) {
		t.Errorf("18:00 should wait until 09:00 tomorrow, got %v", next)
	}
	if _, wait := ruleStartWait("09:00", "17:00", at(9, 0)); wait {
		t.Error("09:00 is the first minute of the window")
	}
	if _, wait := ruleStartWait("09:00", "17:00", at(17, 0)); !wait {
		t.Error("17:00 is outside the window")
	}
}

func TestSmartRuleWindowSchedulesInsteadOfStarting(t *testing.T) {
	a, _, _ := ruleApp(t)
	now := time.Now()
	// A window that is closed right now: starts two hours from now and lasts one hour.
	from := now.Add(2 * time.Hour).Format("15:04")
	to := now.Add(3 * time.Hour).Format("15:04")
	a.state.SmartRules = []SmartRule{{ID: "r1", Name: "Later", Enabled: true, Extensions: []string{"iso"}, StartFrom: from, StartTo: to}}
	repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://h.test/disc.iso", "Name": ""})
	j := a.state.Jobs[0]
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "start", "Folder": a.state.Folder, "Name": j.Name, "QueueID": "main"})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if j.Status != "scheduled" || j.ScheduledAt <= now.Unix() || j.ScheduledAt > now.Add(3*time.Hour).Unix() {
		t.Fatalf("not scheduled for the window: status=%s at=%d", j.Status, j.ScheduledAt)
	}
	// Inside the window the same rule lets it start.
	a.state.SmartRules[0].StartFrom = now.Add(-time.Hour).Format("15:04")
	a.state.SmartRules[0].StartTo = now.Add(time.Hour).Format("15:04")
	repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://h.test/disc2.iso", "Name": ""})
	j2 := a.state.Jobs[1]
	repairRequest(t, a, "decision", map[string]interface{}{"ID": j2.ID, "Action": "start", "Folder": a.state.Folder, "Name": j2.Name, "QueueID": "main"})
	if j2.Status == "scheduled" {
		t.Fatal("scheduled inside the window")
	}
}

func TestSmartRuleSizeRuleAppliesInReviewOnceSizeIsKnown(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 3<<20)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		http.ServeContent(w, r, "", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer s.Close()
	a, _, big := ruleApp(t)
	a.state.SmartRules = []SmartRule{{ID: "r1", Name: "Over 2 MB", Enabled: true, LargerMB: 2, Folder: big}}
	repairRequest(t, a, "prepare", map[string]interface{}{"URL": s.URL + "/pack.zip", "Name": ""})
	j := a.state.Jobs[0]
	if j.RuleID != "" {
		t.Fatal("size rule applied before the size was known")
	}
	w := repairRequest(t, a, "metadata", map[string]interface{}{"ID": j.ID})
	var out map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &out)
	rule, _ := out["rule"].(map[string]interface{})
	if rule == nil || rule["Folder"] != big || j.RuleID != "r1" || j.Folder != big {
		t.Fatalf("review did not apply the size rule: %s folder=%q", w.Body.String(), j.Folder)
	}
}

func TestSmartRuleDoesNotTouchExistingFiles(t *testing.T) {
	a, docs, _ := ruleApp(t)
	os.MkdirAll(a.state.Folder, 0o755)
	old := filepath.Join(a.state.Folder, "keep.zip")
	os.WriteFile(old, []byte("x"), 0o644)
	a.state.SmartRules = []SmartRule{{ID: "r1", Name: "Zips", Enabled: true, Extensions: []string{"zip"}, Folder: docs}}
	repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://h.test/new.zip", "Name": ""})
	if b, e := os.ReadFile(old); e != nil || string(b) != "x" {
		t.Fatal("existing file touched")
	}
}
