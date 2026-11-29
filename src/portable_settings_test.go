package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPortableSettingsAllowlistAndRoundTrip(t *testing.T) {
	a := testApp(t)
	a.state.Folder = "private-folder"
	a.state.ManualURLHistory = []string{"https://private.test/token"}
	a.state.Jobs = []*Job{{URL: "https://private.test/other"}}
	a.state.Theme = "dark"
	a.state.Language = "en"
	v := a.portableSettingsSnapshot()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{"private-activation", "private-folder", "private.test", "Activation", "DownloadQuota", "Jobs"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("exported private field", secret)
		}
	}
	parsed, e := decodePortableSettings(raw)
	if e != nil || parsed.Preferences.MaxConnections != a.state.MaxConnections {
		t.Fatal(e)
	}
}
func TestPortableSettingsRejectsUnknownVersionAndUnsafeData(t *testing.T) {
	a := testApp(t)
	a.state.Theme = "dark"
	a.state.Language = "en"
	v := a.portableSettingsSnapshot()
	raw, _ := json.Marshal(v)
	for _, bad := range [][]byte{append(append([]byte{}, raw...), raw...), bytes.Replace(raw, []byte(`"Version":1`), []byte(`"Version":2`), 1), bytes.Replace(raw, []byte(`"Preferences":{`), []byte(`"Preferences":{"Activation":"x",`), 1), bytes.Repeat([]byte(" "), 65537)} {
		if _, e := decodePortableSettings(bad); e == nil {
			t.Fatal("accepted invalid settings")
		}
	}
	v.Preferences.ManualUserAgent = "bad\nheader"
	raw, _ = json.Marshal(v)
	if _, e := decodePortableSettings(raw); e == nil {
		t.Fatal("accepted newline UA")
	}
}

func TestPortableSettingsStrictShapeAndNoSnapshotAlias(t *testing.T) {
	a := testApp(t)
	v := a.portableSettingsSnapshot()
	if v.Preferences.Theme != "dark" {
		t.Fatal("default not normalized")
	}
	a.state.DownloadToolbar = &DownloadToolbar{Size: "normal", Buttons: append([]ToolbarButton(nil), v.Preferences.Toolbar.Buttons...)}
	a.state.ListAppearance = &DownloadListAppearance{FontSize: 13, Columns: append([]DownloadColumn(nil), v.Preferences.Appearance.Columns...)}
	snapshot := a.portableSettingsSnapshot()
	snapshot.Preferences.Toolbar.Buttons[0].Visible = false
	snapshot.Preferences.Appearance.Columns[0].Width = 300
	if !a.state.DownloadToolbar.Buttons[0].Visible || a.state.ListAppearance.Columns[0].Width == 300 {
		t.Fatal("snapshot alias")
	}
	raw, _ := json.Marshal(v)
	for _, bad := range [][]byte{bytes.Replace(raw, []byte(`"Version":1`), []byte(`"Version":1,"Version":1`), 1), bytes.Replace(raw, []byte(`"Theme":"dark"`), []byte(`"theme":"dark"`), 1), bytes.Replace(raw, []byte(`"HideCompletion":false,`), nil, 1), bytes.Replace(raw, []byte(`"Toolbar":{`), []byte(`"Toolbar":null,"old":{`), 1)} {
		if _, e := decodePortableSettings(bad); e == nil {
			t.Fatal("accepted ambiguous shape", string(bad))
		}
	}
}
func TestPortableSettingsApplyCASPreservesPrivateStateAndSaveRollback(t *testing.T) {
	a := testApp(t)
	a.state.Folder = "original"
	a.state.ManualURLHistory = []string{"https://private.test"}
	q := a.queueByID("main")
	j := &Job{ID: "unchanged", Status: "queued", Folder: "old"}
	a.state.Jobs = []*Job{j}
	v := a.portableSettingsSnapshot()
	v.Preferences.Theme = "light"
	raw, _ := json.Marshal(v)
	token := settingsToken(a.portableSettingsSnapshot())
	if a.applyPortableSettings(raw, "") == nil {
		t.Fatal("missing CAS")
	}
	if e := a.applyPortableSettings(raw, token); e != nil {
		t.Fatal(e)
	}
	if a.state.Folder != "original" || a.state.Jobs[0] != j || a.queueByID("main") != q || len(a.state.ManualURLHistory) != 1 {
		t.Fatal("private state touched")
	}
	if a.applyPortableSettings(raw, token) == nil {
		t.Fatal("stale CAS")
	}
	token = settingsToken(a.portableSettingsSnapshot())
	v.Preferences.Theme = "dark"
	raw, _ = json.Marshal(v)
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if a.applyPortableSettings(raw, token) == nil || a.state.Theme != "light" {
		t.Fatal("save failure leaked")
	}
}

func TestPortableImportReviewBindsFileAndStateAndBlocksActive(t *testing.T) {
	a := testApp(t)
	v := a.portableSettingsSnapshot()
	v.Preferences.Theme = "light"
	raw, _ := json.Marshal(v)
	token, e := a.portableImportToken(raw)
	if e != nil {
		t.Fatal(e)
	}
	v.Preferences.Theme = "system"
	changed, _ := json.Marshal(v)
	if a.applyReviewedPortableSettings(changed, token) == nil {
		t.Fatal("changed file accepted")
	}
	j := &Job{ID: "active", Running: true}
	a.state.Jobs = []*Job{j}
	if a.applyReviewedPortableSettings(raw, token) == nil {
		t.Fatal("active transfer changed")
	}
	j.Running = false
	a.quotaExternalOperations = 1
	if a.applyReviewedPortableSettings(raw, token) == nil {
		t.Fatal("active video request changed")
	}
	a.quotaExternalOperations = 0
	a.state.Limit = 123
	if a.applyReviewedPortableSettings(raw, token) == nil {
		t.Fatal("changed state accepted")
	}
	token, _ = a.portableImportToken(raw)
	if e = a.applyReviewedPortableSettings(raw, token); e != nil {
		t.Fatal(e)
	}
}

func TestPortableSettingsLegacyNormalizationAndNoop(t *testing.T) {
	for _, n := range []int{0, -1, 40} {
		a := testApp(t)
		a.state.MaxConnections = n
		a.state.Theme = "sepia"
		a.state.Limit = -100
		a.state.ManualUserAgent = "  Agent/1  "
		v := a.portableSettingsSnapshot()
		raw, _ := json.Marshal(v)
		if _, e := decodePortableSettings(raw); e != nil {
			t.Fatal(n, e)
		}
		want := n
		if want < 1 {
			want = 4
		}
		if want > 32 {
			want = 32
		}
		if v.Preferences.MaxConnections != want || v.Preferences.Theme != "dark" || v.Preferences.Limit != 0 || v.Preferences.ManualUserAgent != "Agent/1" {
			t.Fatal(v)
		}
	}
	a := testApp(t)
	raw, _ := json.Marshal(a.portableSettingsSnapshot())
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if e := a.applyPortableSettings(raw, settingsToken(a.portableSettingsSnapshot())); e != nil {
		t.Fatal("no-op tried to save", e)
	}
}

func TestPortableSettingsAPIGuardsMalformedPreviewAndApply(t *testing.T) {
	a := testApp(t)
	for _, body := range []string{`{"Action":"export"} {}`, `{"Action":"export","Unknown":1}`, `{"Action":"preview","Data":"{}"}`} {
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/portable-settings", strings.NewReader(body))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+a.host)
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code == 200 {
			t.Fatal("malformed accepted", body)
		}
	}
	for _, bad := range []string{"header", "origin", "host", "token"} {
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/portable-settings", strings.NewReader(`{"Action":"export"}`))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+a.host)
		switch bad {
		case "header":
			r.Header.Del("X-Sail")
		case "origin":
			r.Header.Set("Origin", "https://other.test")
		case "host":
			r.Host = "other.test"
		case "token":
			r.URL.Path = "/wrong/portable-settings"
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code == 200 {
			t.Fatal("guard failed", bad)
		}
	}
}

func TestPortableSettingsAPIReviewApplyFailureAndActive(t *testing.T) {
	a := testApp(t)
	v := a.portableSettingsSnapshot()
	v.Preferences.Theme = "light"
	raw, _ := json.Marshal(v)
	call := func(action, token string) *httptest.ResponseRecorder {
		payload, _ := json.Marshal(map[string]string{"Action": action, "Data": string(raw), "ReviewToken": token})
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/portable-settings", bytes.NewReader(payload))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+a.host)
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	w := call("preview", "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var preview struct{ ReviewToken string }
	json.Unmarshal(w.Body.Bytes(), &preview)
	if a.state.Theme == "light" || preview.ReviewToken == "" {
		t.Fatal("preview changed state")
	}
	a.state.Jobs = []*Job{{ID: "run", Running: true}}
	w = call("apply", preview.ReviewToken)
	if w.Code == 200 || a.state.Theme == "light" {
		t.Fatal("active apply accepted")
	}
	a.state.Jobs = nil
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w = call("apply", preview.ReviewToken)
	if w.Code == 200 || a.state.Theme == "light" {
		t.Fatal("failed save changed state")
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
	w = call("apply", preview.ReviewToken)
	if w.Code != 200 || a.state.Theme != "light" {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestPortableSnapshotDoesNotNormalizeLiveColumnSlice(t *testing.T) {
	a := testApp(t)
	v := defaultListAppearance()
	v.Columns[0].Visible = false
	a.state.ListAppearance = &v
	s := a.portableSettingsSnapshot()
	if a.state.ListAppearance.Columns[0].Visible || !s.Preferences.Appearance.Columns[0].Visible {
		t.Fatal("snapshot mutated live columns")
	}
}

func TestPortableSettingsRejectsExtensionAndMissingOrigin(t *testing.T) {
	a := testApp(t)
	for _, origin := range []string{"", "chrome-extension://paired", "moz-extension://paired", "https://foreign.test"} {
		for _, action := range []string{"export", "preview", "apply"} {
			payload, _ := json.Marshal(map[string]string{"Action": action})
			r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/portable-settings", bytes.NewReader(payload))
			r.Header.Set("X-Sail", "1")
			r.Header.Set("Origin", origin)
			w := httptest.NewRecorder()
			a.handler(w, r)
			if w.Code != 403 {
				t.Fatal(origin, action, w.Code)
			}
		}
	}
}

func TestPortableImportQueuedAndScheduledPolicyTiming(t *testing.T) {
	for _, status := range []string{"queued", "scheduled"} {
		t.Run(status, func(t *testing.T) {
			a := testApp(t)
			a.state.ManualUserAgent = "OldAgent/1"
			a.state.PreserveServerDate = false
			a.state.MaxConnections = 4
			var agents []string
			var mu sync.Mutex
			payload := bytes.Repeat([]byte("policy"), 220000)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				agents = append(agents, r.UserAgent())
				mu.Unlock()
				w.Header().Set("ETag", `"policy"`)
				http.ServeContent(w, r, "file", time.Date(1994, 11, 6, 8, 49, 37, 0, time.UTC), bytes.NewReader(payload))
			}))
			defer server.Close()
			w := httptest.NewRecorder()
			a.prepareDownload(w, server.URL, "file.bin", "")
			j := a.state.Jobs[0]
			j.Folder = t.TempDir()
			j.Status = status
			j.ScheduledAt = 9999999999
			v := a.portableSettingsSnapshot()
			v.Preferences.ManualUserAgent = "NewAgent/2"
			v.Preferences.PreserveServerDate = true
			v.Preferences.MaxConnections = 2
			raw, _ := json.Marshal(v)
			token, _ := a.portableImportToken(raw)
			if e := a.applyReviewedPortableSettings(raw, token); e != nil {
				t.Fatal(e)
			}
			if j.UserAgent != "OldAgent/1" || j.PreserveServerDate || j.Status != status || j.ScheduledAt != 9999999999 {
				t.Fatal("captured policy or scheduling changed")
			}
			j.Status = "downloading"
			j.Running = true
			a.download(context.Background(), j)
			if j.Status != "complete" || j.SegmentCount != 2 || j.ServerDate != "" {
				t.Fatal(j.Status, j.Error, j.SegmentCount, j.ServerDate)
			}
			for _, ua := range agents {
				if ua != "OldAgent/1" {
					t.Fatal("old job adopted new UA", ua)
				}
			}
		})
	}
}
