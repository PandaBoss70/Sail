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

func TestAuditV11ErrorSanitizedAllPaths(t *testing.T) {
	for _, conn := range []int{1, 4} {
		for _, kind := range []string{"away", "login"} {
			other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("other contacted") }))
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if kind == "away" {
					http.Redirect(w, r, strings.Replace(other.URL, "https://", "https://usr:pw0@", 1)+"/x?X-Signature=SIGNEDTOKEN123#frag", 302)
					return
				}
				w.WriteHeader(401)
			}))
			trustServers(t, srv, other)
			a := testApp(t)
			a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
			a.state.MaxConnections = conn
			v, _ := a.credentials.Add(srv.URL, "bob", []byte("s3cretPASS"))
			j := &Job{ID: "e", URL: srv.URL + "/a.bin?sig=ORIGTOKEN9", Name: "a.bin", Status: "downloading", Running: true, Folder: t.TempDir(), CredentialID: v.ID}
			a.state.Jobs = []*Job{j}
			a.download(context.Background(), j)
			a.mu.Lock()
			a.save()
			a.mu.Unlock()
			st, _ := os.ReadFile(filepath.Join(a.dir, "state.json"))
			t.Logf("conn=%d %s status=%s err=%q", conn, kind, j.Status, j.Error)
			for _, bad := range []string{"SIGNEDTOKEN123", "usr:pw0", "frag", "s3cretPASS", "ORIGTOKEN9"} {
				if strings.Contains(j.Error, bad) || strings.Contains(string(st), bad) {
					if bad == "ORIGTOKEN9" && !strings.Contains(string(st), "\"URL\"") {
						continue
					}
					t.Logf("  contains %s: err=%v state=%v", bad, strings.Contains(j.Error, bad), strings.Contains(string(st), bad))
				}
			}
			srv.Close()
			other.Close()
		}
	}
}
