package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserHintsSeparateFromEngine(t *testing.T) {
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://files.example.test/final.zip", "OriginalURL": "https://drive.example.test/initial", "Name": "folder.zip", "RequestID": "browser-7-123", "BrowserMIME": "application/zip", "BrowserTotal": 1234})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	if j.BrowserMetadata == nil || j.BrowserMetadata.TotalBytes != 1234 || j.BrowserMetadata.MIME != "application/zip" || j.Total != -1 || j.Done != 0 || j.Running || j.Status != "pending" {
		t.Fatalf("incorrect hints/state: %+v", j)
	}
	loaded, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if loaded.state.Jobs[0].BrowserMetadata.TotalBytes != 1234 {
		t.Fatal("hints not durable")
	}
}
func TestBrowserHintsUnknownAndUntrusted(t *testing.T) {
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/final.zip", "RequestID": "browser-1-123", "Name": "../bad.zip"})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	if j.BrowserMetadata.TotalBytes != -1 || j.Name != "bad.zip" {
		t.Fatal(j)
	}
	w = repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/a", "OriginalURL": "file:///private", "RequestID": "browser-2-123"})
	if w.Code == 200 || len(a.state.Jobs) != 1 {
		t.Fatal("accepted invalid origin")
	}
}
func TestBrowserFallbackGuardsAndCancel(t *testing.T) {
	for _, status := range []string{"pending", "error", "paused", "canceled", "queued", "scheduled", "downloading", "complete"} {
		t.Run(status, func(t *testing.T) {
			a := testApp(t)
			j := &Job{ID: "job", Name: "a.zip", Status: status, RequestID: "browser-1-123", Decision: "accepted"}
			a.state.Jobs = []*Job{j}
			w := repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID})
			allowed := status == "pending" || status == "error" || status == "paused" || status == "canceled"
			if (w.Code == 200) != allowed {
				t.Fatal(status, w.Code, w.Body.String())
			}
			if allowed && (j.Decision != "browser" || j.Status != "canceled") {
				t.Fatal(j)
			}
		})
	}
	a := testApp(t)
	j := &Job{ID: "job", Status: "error", RequestID: "browser-1-123", Running: true}
	a.state.Jobs = []*Job{j}
	if repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID}).Code == 200 {
		t.Fatal("running returned")
	}
	j.Running = false
	j.Status = "canceled"
	j.Decision = "cancel"
	if repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID}).Code == 200 {
		t.Fatal("explicit cancel undone")
	}
	j.RequestID = "manual"
	j.Decision = "accepted"
	j.Status = "error"
	if repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID}).Code == 200 {
		t.Fatal("manual job returned")
	}
}
func TestBrowserHintDoesNotMakeHTMLAFile(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>not a zip</html>"))
	}))
	defer s.Close()
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": s.URL, "Name": "folder.zip", "RequestID": "browser-1-123", "BrowserMIME": "application/zip", "BrowserTotal": 999})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	j.Running = true
	j.Status = "downloading"
	a.download(context.Background(), j)
	if j.Status != "error" || j.Done != 0 {
		t.Fatalf("false success: %+v", j)
	}
	if _, e := os.Stat(filepath.Join(a.state.Folder, j.Name)); !os.IsNotExist(e) {
		t.Fatal("HTML saved as ZIP")
	}
}
func TestBrowserFinalURLIndependentTransfer(t *testing.T) {
	payload := []byte("PK\x03\x04standalone Sail fixture")
	var browserCookie bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			browserCookie = true
		}
		if r.URL.Path == "/initial" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("confirmation"))
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Write(payload)
	}))
	defer s.Close()
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": s.URL + "/final.zip", "OriginalURL": s.URL + "/initial", "Name": "folder.zip", "RequestID": "browser-1-123", "BrowserMIME": "application/zip", "BrowserTotal": 999})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	j.Running = true
	j.Status = "downloading"
	a.download(context.Background(), j)
	content, e := os.ReadFile(filepath.Join(a.state.Folder, j.Name))
	if e != nil || !bytes.Equal(content, payload) || j.Status != "complete" || browserCookie {
		b, _ := json.Marshal(j)
		t.Fatal(e, string(b))
	}
	if j.Total != int64(len(payload)) {
		t.Fatal("engine used browser hint as verified total")
	}
}
