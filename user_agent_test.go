package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestManualUserAgentValidationCaptureAndRollback(t *testing.T) {
	a := testApp(t)
	old := a.settingsTokens()["manual-user-agent"]
	if e := a.saveManualUserAgent("CustomAgent/2.0 (test)"); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil || b.state.ManualUserAgent != a.state.ManualUserAgent {
		t.Fatal(e)
	}
	for _, bad := range []string{"x\r\nInjected: x", " العربية", string(make([]byte, 513))} {
		if e := a.saveManualUserAgent(bad); e == nil {
			t.Fatal("invalid accepted")
		}
	}
	w := repairRequest(t, a, "manual-user-agent", map[string]interface{}{"ManualUserAgent": "changed", "ExpectedSettingsToken": old})
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
	w = repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/manual.zip", "Name": "manual.zip"})
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	j := a.state.Jobs[len(a.state.Jobs)-1]
	if j.UserAgent != "CustomAgent/2.0 (test)" {
		t.Fatal(j.UserAgent)
	}
	w = repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/browser.zip", "RequestID": "browser-agent"})
	if w.Code != 200 || a.state.Jobs[len(a.state.Jobs)-1].UserAgent != "" {
		t.Fatal("browser contaminated")
	}
	ids, e := a.admitBatch([]BatchAdmissionEntry{{URL: "https://example.test/batch.zip", Name: "batch.zip"}}, "main", t.TempDir(), "ua-manual")
	if e != nil {
		t.Fatal(e)
	}
	for _, j := range a.state.Jobs {
		if j.ID == ids[0] && j.UserAgent != "CustomAgent/2.0 (test)" {
			t.Fatal("batch not captured")
		}
	}
	ids, e = a.admitBatch([]BatchAdmissionEntry{{URL: "https://example.test/collector.zip", Name: "collector.zip"}}, "main", t.TempDir(), "ua-browser", true)
	if e != nil {
		t.Fatal(e)
	}
	for _, j := range a.state.Jobs {
		if j.ID == ids[0] && j.UserAgent != "" {
			t.Fatal("collector contaminated")
		}
	}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if e := a.saveManualUserAgent("changed"); e == nil || a.state.ManualUserAgent != "CustomAgent/2.0 (test)" {
		t.Fatal("failed save leaked")
	}
}
func TestManualUserAgentActualDirectParallelAndMetadata(t *testing.T) {
	for _, connections := range []int{1, 4} {
		t.Run(string(rune('0'+connections)), func(t *testing.T) {
			a := testApp(t)
			payload := make([]byte, 2*1024*1024)
			var mu sync.Mutex
			seen := []string{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen = append(seen, r.Method+":"+r.UserAgent())
				mu.Unlock()
				w.Header().Set("ETag", `"ua-sample"`)
				http.ServeContent(w, r, "file.bin", time.Time{}, bytes.NewReader(payload))
			}))
			defer srv.Close()
			a.state.MaxConnections = connections
			a.state.ManualUserAgent = "ChosenClient/3"
			w0 := repairRequest(t, a, "prepare", map[string]interface{}{"URL": srv.URL + "/file.bin", "Name": "sample.bin"})
			if w0.Code != 200 {
				t.Fatal(w0.Code)
			}
			j := a.state.Jobs[len(a.state.Jobs)-1]
			j.URL = srv.URL + "/file.bin"
			j.Folder = t.TempDir()
			req := httptest.NewRequest("GET", "http://"+a.host+"/metadata", nil)
			w := httptest.NewRecorder()
			a.metadata(w, req, j.ID)
			a.state.ManualUserAgent = "LaterClient/4"
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Status, j.Error)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(seen) < 2 {
				t.Fatal(seen)
			}
			for _, v := range seen {
				if !strings.HasSuffix(v, ":ChosenClient/3") {
					t.Fatal(seen)
				}
			}
		})
	}
}

func TestUserAgentReplacementAndRedirectActual(t *testing.T) {
	payload := bytes.Repeat([]byte("checked-data"), 10000)
	var mu sync.Mutex
	seen := []string{}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+":"+r.UserAgent())
		mu.Unlock()
		w.Header().Set("ETag", `"same-label"`)
		http.ServeContent(w, r, "a.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+":"+r.UserAgent())
		mu.Unlock()
		http.Redirect(w, r, target.URL+"/file.bin", http.StatusFound)
	}))
	defer redirect.Close()
	a := testApp(t)
	j := &Job{ID: "ua-replace", URL: "https://example.test/old", Name: "ua.bin", UserAgent: "RetainedClient/5", Status: "paused", ETag: `"same-label"`, Done: 32000, Total: int64(len(payload))}
	a.state.Jobs = []*Job{j}
	_, part := a.paths(j)
	os.MkdirAll(filepath.Dir(part), 0700)
	if e := os.WriteFile(part, payload[:32000], 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.replaceDownloadAddress(context.Background(), j.ID, redirect.URL); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 4 {
		t.Fatal(seen)
	}
	for _, v := range seen {
		if !strings.HasSuffix(v, ":RetainedClient/5") {
			t.Fatal(seen)
		}
	}
}

func TestManualUserAgentWhitespaceCanonical(t *testing.T) {
	a := testApp(t)
	for _, value := range []string{"", " ", "      "} {
		if e := a.saveManualUserAgent(value); e != nil || a.state.ManualUserAgent != "" {
			t.Fatal(value, e)
		}
		req := httptest.NewRequest("GET", "https://example.test/a", nil)
		setDownloadUserAgent(req, a.state.ManualUserAgent)
		if req.UserAgent() != defaultManualUserAgent {
			t.Fatal(req.UserAgent())
		}
	}
	if e := a.saveManualUserAgent("  Agent/2 (test)  "); e != nil || a.state.ManualUserAgent != "Agent/2 (test)" {
		t.Fatal(e, a.state.ManualUserAgent)
	}
}
