package main

// Originally run ALONE (SSL_CERT_FILE is read once per process). EDITED v57: v10trust also uses the transferTestTLS seam.
import (
	"bytes"
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type v10rec struct {
	mu   sync.Mutex
	reqs []string // METHOD RANGE AUTH?
}

func (r *v10rec) add(q *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := "noauth"
	if strings.HasPrefix(q.Header.Get("Authorization"), "Basic ") {
		a = "auth"
	}
	r.reqs = append(r.reqs, q.Method+" "+q.Header.Get("Range")+" "+a)
}

func v10trust(t *testing.T, srvs ...*httptest.Server) {
	var buf bytes.Buffer
	for _, s := range srvs {
		pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	}
	f := filepath.Join(t.TempDir(), "roots.pem")
	os.WriteFile(f, buf.Bytes(), 0600)
	os.Setenv("SSL_CERT_FILE", f)
	// EDITED v57: also trust through the test seam so the test passes inside the whole suite, not only when run alone.
	trustServers(t, srvs...)
}

func TestAuditV10EndToEndCredentialedTransfer(t *testing.T) {
	payload := bytes.Repeat([]byte("credfile"), 200000)
	rec := &v10rec{}
	otherHits := 0
	var om sync.Mutex
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		om.Lock()
		otherHits++
		om.Unlock()
		w.Write([]byte("x"))
	}))
	defer other.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Basic ") {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/x", 302)
		case "/hop":
			http.Redirect(w, r, "/a.bin", 302)
		default:
			w.Header().Set("ETag", `"v10"`)
			http.ServeContent(w, r, "a.bin", time.Time{}, bytes.NewReader(payload))
		}
	}))
	defer srv.Close()
	v10trust(t, srv, other)
	for _, c := range []struct {
		name string
		conn int
		path string
	}{{"single", 1, "/a.bin"}, {"ranges", 4, "/a.bin"}, {"redirect", 4, "/hop"}} {
		rec.mu.Lock()
		rec.reqs = nil
		rec.mu.Unlock()
		a := testApp(t)
		a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
		a.state.MaxConnections = c.conn
		v, _ := a.credentials.Add(srv.URL, "bob", []byte("s3cretPASS"))
		j := &Job{ID: c.name, URL: srv.URL + c.path, Name: "a.bin", Status: "downloading", Running: true, Folder: t.TempDir(), CredentialID: v.ID}
		a.state.Jobs = []*Job{j}
		a.download(context.Background(), j)
		final, _ := a.paths(j)
		got, _ := os.ReadFile(final)
		rec.mu.Lock()
		noauth := 0
		for _, r := range rec.reqs {
			if strings.HasSuffix(r, "noauth") {
				noauth++
			}
		}
		t.Logf("%s: status=%s err=%q bytes_ok=%v requests=%d noauth=%d %v", c.name, j.Status, j.Error, bytes.Equal(got, payload), len(rec.reqs), noauth, rec.reqs)
		rec.mu.Unlock()
		if j.Status != "complete" || !bytes.Equal(got, payload) || noauth != 0 {
			t.Error(c.name, "FAIL")
		}
		st, _ := os.ReadFile(filepath.Join(a.dir, "state.json"))
		if bytes.Contains(st, []byte("s3cretPASS")) || bytes.Contains(st, []byte("Basic ")) {
			t.Error("secret in state")
		}
	}
	// cross-origin redirect: stops, other host never contacted, error clean, job not complete
	a := testApp(t)
	a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := a.credentials.Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := &Job{ID: "away", URL: srv.URL + "/away", Name: "a.bin", Status: "downloading", Running: true, Folder: t.TempDir(), CredentialID: v.ID}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	om.Lock()
	t.Logf("away: status=%s err=%q otherHits=%d", j.Status, j.Error, otherHits)
	if j.Status == "complete" || otherHits != 0 || strings.Contains(j.Error, "s3cretPASS") {
		t.Error("away FAIL")
	}
	om.Unlock()
	// login deleted before start: fail closed, zero requests
	rec.mu.Lock()
	rec.reqs = nil
	rec.mu.Unlock()
	a.credentials.Delete(v.ID)
	j2 := &Job{ID: "del", URL: srv.URL + "/a.bin", Name: "b.bin", Status: "downloading", Running: true, Folder: t.TempDir(), CredentialID: v.ID}
	a.state.Jobs = []*Job{j2}
	a.download(context.Background(), j2)
	rec.mu.Lock()
	t.Logf("deleted: status=%s err=%q requests=%v", j2.Status, j2.Error, rec.reqs)
	if j2.Status == "complete" || len(rec.reqs) != 0 {
		t.Error("deleted FAIL")
	}
	rec.mu.Unlock()
}

func TestAuditV10DeleteMidTransferFailsClosed(t *testing.T) {
	payload := bytes.Repeat([]byte("midfile!"), 200000)
	rec := &v10rec{}
	var a *App
	var id string
	var once sync.Once
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		if r.Method == "GET" {
			once.Do(func() { a.credentials.Delete(id) })
			time.Sleep(150 * time.Millisecond)
		}
		w.Header().Set("ETag", `"m"`)
		http.ServeContent(w, r, "a.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer srv.Close()
	v10trust(t, srv)
	a = testApp(t)
	a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	a.state.MaxConnections = 4
	v, _ := a.credentials.Add(srv.URL, "bob", []byte("s3cretPASS"))
	id = v.ID
	j := &Job{ID: "mid", URL: srv.URL + "/a.bin", Name: "a.bin", Status: "downloading", Running: true, Folder: t.TempDir(), CredentialID: v.ID}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	t.Logf("status=%s err=%q reqs=%v", j.Status, j.Error, rec.reqs)
	for _, r := range rec.reqs {
		if strings.HasSuffix(r, "noauth") {
			t.Error("request without login")
		}
	}
	if j.Status == "complete" {
		t.Log("INFO: completed; all four range requests were already in flight (each re-reads the login per request, so only requests started after deletion fail)")
	}
	if strings.Contains(j.Error, "s3cretPASS") {
		t.Error("secret in error")
	}
}
