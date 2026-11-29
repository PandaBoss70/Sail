package main

import (
	"archive/zip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestActualDriveEarlyServer(t *testing.T) {
	if os.Getenv("SAIL_DRIVE_E2E") != "1" {
		t.Skip("local actual-site harness")
	}
	a := testApp(t)
	a.state.Folder = t.TempDir()
	a.state.MaxConnections = 1
	srv := httptest.NewServer(http.HandlerFunc(a.handler))
	defer srv.Close()
	a.host = strings.TrimPrefix(srv.URL, "http://")
	os.WriteFile("/tmp/sail-language-drive-connection", []byte(srv.URL+"/"+a.token+"/"), 0600)
	deadline := time.Now().Add(150 * time.Second)
	for time.Now().Before(deadline) {
		a.scheduleStep()
		a.mu.Lock()
		if len(a.state.Jobs) > 0 {
			j := a.state.Jobs[0]
			if j.Status == "complete" {
				b, _ := json.Marshal(map[string]interface{}{"status": j.Status, "done": j.Done, "total": j.Total, "name": j.Name})
				os.WriteFile("/downloads/sail-languages/drive-engine-merged-result.json", b, 0600)
				z, e := zip.OpenReader(filepath.Join(a.state.Folder, j.Name))
				if e != nil {
					a.mu.Unlock()
					t.Fatal(e)
				}
				count := len(z.File)
				z.Close()
				a.mu.Unlock()
				if count != 9 {
					t.Fatal(count)
				}
				t.Logf("Real generated Drive ZIP completed independently: %s; entries=%d", b, count)
				time.Sleep(10 * time.Second)
				return
			}
			if j.Status == "error" {
				e := j.Error
				a.mu.Unlock()
				t.Fatal(e)
			}
		}
		a.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("timed out")
}
