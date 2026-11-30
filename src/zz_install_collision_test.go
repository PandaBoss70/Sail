package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Installed filename collision: a download whose final path is an existing program file.
func TestAuditPkg3DownloadCollidesWithProgramOrData(t *testing.T) {
	o := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("DOWNLOADED-BYTES")) }))
	defer o.Close()
	for _, c := range []struct{ name, file string }{{"Sail.exe", "Sail.exe"}, {"unins000.exe", "unins000.exe"}, {"state.json", "state.json"}} {
		a := testApp(t)
		a.vtTestAllowPrivate = true
		dir := t.TempDir()
		if c.file == "state.json" {
			dir = a.dir
		}
		fp := filepath.Join(dir, c.file)
		if c.file != "state.json" {
			os.WriteFile(fp, []byte("ORIGINAL-INSTALLED-FILE"), 0600)
		}
		before, _ := os.ReadFile(fp)
		if e := a.applySettings(dir, 0, 4, nil, nil, nil); e != nil {
			t.Fatal(e)
		}
		j := &Job{ID: "c", URL: o.URL + "/x", Name: c.name, Status: "queued", Running: true, Folder: dir, Total: -1, QueueID: "main"}
		a.state.Jobs = []*Job{j}
		a.download(context.Background(), j)
		after, _ := os.ReadFile(fp)
		t.Logf("folder=install-like dir, name=%-13s status=%-10s error=%q file changed=%v", c.name, j.Status, j.Error, string(before) != string(after))
		if c.file == "state.json" {
			if strings.Contains(string(after), "DOWNLOADED-BYTES") {
				t.Errorf("DEFECT: download overwrote state.json")
			}
		} else if string(before) != string(after) {
			t.Errorf("DEFECT: download overwrote %s", c.file)
		}
	}
}
