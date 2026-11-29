package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// Real a.download runs against local TLS servers. The only seam is transferTestTLS (trust for the test certificate).
type authLog struct {
	mu   sync.Mutex
	rows []string // METHOD path range auth
	cond []string // conditional and validator headers per request, same order as rows
}

func (l *authLog) add(r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, r.Method+" "+r.URL.Path+" "+r.Header.Get("Range")+" "+r.Header.Get("Authorization"))
	l.cond = append(l.cond, "If-Range="+r.Header.Get("If-Range")+" If-Match="+r.Header.Get("If-Match")+" If-None-Match="+r.Header.Get("If-None-Match")+" If-Modified-Since="+r.Header.Get("If-Modified-Since")+" If-Unmodified-Since="+r.Header.Get("If-Unmodified-Since"))
}
func (l *authLog) conds() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.cond...)
}
func (l *authLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.rows...)
}

func trustServers(t *testing.T, servers ...*httptest.Server) {
	pool := x509.NewCertPool()
	for _, s := range servers {
		pool.AddCert(s.Certificate())
	}
	transferTestTLS = &tls.Config{RootCAs: pool}
	t.Cleanup(func() { transferTestTLS = nil })
}

func wantAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// authFileServer serves data (with ranges and an ETag) only to requests that carry the right login.
func authFileServer(l *authLog, data []byte, auth string) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.add(r)
		if r.Header.Get("Authorization") != auth {
			w.Header().Set("WWW-Authenticate", `Basic realm="files"`)
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/hop":
			http.Redirect(w, r, "/big.bin", 302)
			return
		}
		w.Header().Set("ETag", `"e2e"`)
		http.ServeContent(w, r, "big.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
}

func credJob(a *App, srvURL, path, id, cred string) *Job {
	j := &Job{ID: id, URL: srvURL + path, Name: id + ".bin", Status: "downloading", CredentialID: cred}
	a.state.Jobs = append(a.state.Jobs, j)
	return j
}

func TestCredentialedDownloadParallelBytes(t *testing.T) {
	data := bytes.Repeat([]byte("parallel-login-0123456789-"), 200000) // 5.2 MB
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/big.bin", "par", v.ID)
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("download failed", e, j.Status, j.Error)
	}
	var heads, ranges int
	for _, r := range l.all() {
		if !strings.HasSuffix(r, wantAuth("bob", "s3cretPASS")) {
			t.Fatal("request without the login:", r)
		}
		if strings.HasPrefix(r, "HEAD ") {
			heads++
		}
		if strings.HasPrefix(r, "GET ") && strings.Contains(r, "bytes=") {
			ranges++
		}
	}
	if heads < 1 || ranges < 2 {
		t.Fatal("expected a HEAD probe and several range requests", l.all())
	}
	if strings.Contains(j.Error, "s3cretPASS") {
		t.Fatal("secret in job")
	}
	t.Logf("HEAD=%d ranges=%d, every request carried the login", heads, ranges)
}

func TestCredentialedDownloadSequentialAndRedirect(t *testing.T) {
	data := bytes.Repeat([]byte("small-"), 5000) // under the parallel threshold
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/hop", "seq", v.ID)
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("redirected download failed", e, j.Status, j.Error)
	}
	rows := l.all()
	hop := 0
	for _, r := range rows {
		if !strings.HasSuffix(r, wantAuth("bob", "s3cretPASS")) {
			t.Fatal("request without the login:", r)
		}
		if strings.Contains(r, "/hop") {
			hop++
		}
	}
	if hop == 0 || len(rows) < 2 {
		t.Fatal("redirect was not exercised", rows)
	}
}

func TestCredentialedDownloadResume(t *testing.T) {
	data := bytes.Repeat([]byte("resume-login-"), 400000)
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	a.state.Limit = 300000
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/big.bin", "res", v.ID)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(400 * time.Millisecond)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	<-done
	if j.Status != "paused" || j.Done == 0 || j.Done >= int64(len(data)) {
		t.Fatal("pause failed", j.Status, j.Done, j.Error)
	}
	before := len(l.all())
	a.state.Limit = 0
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("resume failed", e, j.Status, j.Error)
	}
	rows := l.all()
	if len(rows) <= before {
		t.Fatal("resume made no requests")
	}
	for _, r := range rows {
		if !strings.HasSuffix(r, wantAuth("bob", "s3cretPASS")) {
			t.Fatal("request without the login:", r)
		}
	}
}

func TestCredentialedDownloadCrossOriginRedirectStops(t *testing.T) {
	l2 := &authLog{}
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l2.add(r)
		w.Write([]byte("elsewhere"))
	}))
	defer other.Close()
	l := &authLog{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.add(r)
		http.Redirect(w, r, other.URL+"/x.bin", 302)
	}))
	defer srv.Close()
	trustServers(t, srv, other)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/get.bin", "xo", v.ID)
	a.download(context.Background(), j)
	if j.Status == "complete" || len(l2.all()) != 0 {
		t.Fatal("must not reach the other origin", j.Status, l2.all())
	}
	if !strings.Contains(j.Error, "redirected to another address") || strings.Contains(j.Error, "s3cretPASS") {
		t.Fatal("unexpected error text", j.Error)
	}
	if f, _ := a.paths(j); fileExists(f) {
		t.Fatal("no file may be published")
	}
}

func TestCredentialedDownloadRevokedLoginMakesNoRequest(t *testing.T) {
	l := &authLog{}
	srv := authFileServer(l, []byte("data"), wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	if e := a.credentialStore().Delete(v.ID); e != nil {
		t.Fatal(e)
	}
	j := credJob(a, srv.URL, "/big.bin", "rev", v.ID)
	a.download(context.Background(), j)
	if j.Status == "complete" || len(l.all()) != 0 {
		t.Fatal("a deleted login must stop the download before any request", j.Status, l.all())
	}
}

func TestDownloadWithoutLoginSendsNoAuthorization(t *testing.T) {
	data := bytes.Repeat([]byte("plain-"), 5000)
	l := &authLog{}
	srv := authFileServer(l, data, "")
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	_ = v
	j := credJob(a, srv.URL, "/big.bin", "plain", "")
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	for _, r := range l.all() {
		if !strings.HasSuffix(r, " ") {
			t.Fatal("a job without a login must send none:", r)
		}
	}
}

func TestDownloadWrongLoginIsCleanError(t *testing.T) {
	l := &authLog{}
	srv := authFileServer(l, []byte("data"), wantAuth("bob", "other-password"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/big.bin", "bad", v.ID)
	a.download(context.Background(), j)
	if j.Status == "complete" || strings.Contains(j.Error, "s3cretPASS") || j.Error != authRefusedMessage {
		t.Fatal("expected a clean 401 error", j.Status, j.Error)
	}
}

func fileExists(p string) bool { _, e := os.Stat(p); return e == nil }

// A redirect target with a signed query and user info must not reach the stored error text.
func TestCredentialedRedirectErrorHidesTargetQuery(t *testing.T) {
	for _, parallel := range []bool{false, true} {
		other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer other.Close()
		var srv *httptest.Server
		srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "HEAD" || r.Header.Get("Range") == "" {
				if r.Method == "HEAD" && parallel {
					w.Header().Set("ETag", `"e"`)
					w.Header().Set("Accept-Ranges", "bytes")
					w.Header().Set("Content-Length", "5000000")
					return
				}
			}
			if r.Header.Get("Range") != "" {
				http.Redirect(w, r, strings.Replace(other.URL, "https://", "https://usr:pw0@", 1)+"/x.bin?X-Signature=SIGNEDTOKEN123#frag", 302)
				return
			}
			http.Redirect(w, r, strings.Replace(other.URL, "https://", "https://usr:pw0@", 1)+"/x.bin?X-Signature=SIGNEDTOKEN123#frag", 302)
		}))
		trustServers(t, srv, other)
		a := credTestApp(t)
		v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
		j := credJob(a, srv.URL, "/get.bin", "q", v.ID)
		a.download(context.Background(), j)
		srv.Close()
		if j.Status == "complete" || j.Error == "" {
			t.Fatal("expected an error", parallel, j.Status)
		}
		for _, bad := range []string{"SIGNEDTOKEN123", "pw0", "usr", "frag", "X-Signature"} {
			if strings.Contains(j.Error, bad) {
				t.Fatal("error text leaks", bad, j.Error)
			}
		}
		if !strings.Contains(j.Error, "redirected to another address") {
			t.Fatal("stop message lost", j.Error)
		}
		a.mu.Lock()
		b, _ := json.Marshal(a.state)
		a.mu.Unlock()
		if strings.Contains(string(b), "SIGNEDTOKEN123") {
			t.Fatal("persisted state leaks")
		}
	}
}

// The review window probe uses the chosen login for its HEAD request (same rules as the download), and an
// unauthenticated 401 or a failed probe still never blocks a download.
func TestReviewProbeUsesLoginAndNeverBlocks(t *testing.T) {
	data := bytes.Repeat([]byte("probe-"), 5000)
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/big.bin", "probe", v.ID)
	// Without the explicit authorization no request is made at all.
	rec := httptest.NewRecorder()
	a.metadata(rec, httptest.NewRequest("GET", "/api/metadata", nil), j.ID)
	if !strings.Contains(rec.Body.String(), "loginPending") || len(l.all()) != 0 {
		t.Fatal("unauthorized probe must not run", rec.Body.String(), l.all())
	}
	rec = httptest.NewRecorder()
	a.metadata(rec, httptest.NewRequest("GET", "/api/metadata", nil), j.ID, true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"size":30000`) {
		t.Fatal("probe should report the real size", rec.Code, rec.Body.String())
	}
	rows := l.all()
	if len(rows) != 1 || !strings.HasPrefix(rows[0], "HEAD ") || !strings.HasSuffix(rows[0], wantAuth("bob", "s3cretPASS")) {
		t.Fatal("probe must send exactly one authenticated HEAD", rows)
	}
	// Login deleted: the probe fails closed (no request) and reports an unknown size without an error.
	a.credentialStore().Delete(v.ID)
	rec = httptest.NewRecorder()
	a.metadata(rec, httptest.NewRequest("GET", "/api/metadata", nil), j.ID, true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"size":-1`) || len(l.all()) != 1 {
		t.Fatal("deleted login must not probe", rec.Body.String(), l.all())
	}
	// A job without a login against the same protected server: 401 means unknown size, download still not blocked by it.
	j2 := credJob(a, srv.URL, "/big.bin", "probe2", "")
	rec = httptest.NewRecorder()
	a.metadata(rec, httptest.NewRequest("GET", "/api/metadata", nil), j2.ID)
	if !strings.Contains(rec.Body.String(), `"size":-1`) {
		t.Fatal(rec.Body.String())
	}
	v2, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j3 := credJob(a, srv.URL, "/big.bin", "probe3", v2.ID)
	a.download(context.Background(), j3)
	f, _ := a.paths(j3)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(got, data) || j3.Status != "complete" {
		t.Fatal("download failed", e, j3.Status, j3.Error)
	}
}

func admitWithLogin(a *App, entries []BatchAdmissionEntry, req, cred string, browser bool) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.admitBatchWithLogin(entries, "main", a.state.Folder, req, cred, browser)
}

func TestBatchWithSavedLogin(t *testing.T) {
	data := bytes.Repeat([]byte("batch-"), 5000)
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	good := []BatchAdmissionEntry{{srv.URL + "/big.bin", "b1.bin"}, {srv.URL + "/hop", "b2.bin"}}
	ids, e := admitWithLogin(a, good, "req-1", v.ID, false)
	if e != nil || len(ids) != 2 {
		t.Fatal(e, ids)
	}
	for _, j := range a.state.Jobs {
		if j.CredentialID != v.ID || j.Source != "Sail batch" {
			t.Fatal("batch job missing the login", j.ID)
		}
	}
	// Same request and login: idempotent. Different or no login with the same request id: refused.
	again, e := admitWithLogin(a, good, "req-1", v.ID, false)
	if e != nil || len(again) != 2 || again[0] != ids[0] {
		t.Fatal("retry should return the same ids", e, again)
	}
	if _, e := admitWithLogin(a, good, "req-1", "", false); e == nil {
		t.Fatal("retry without the login must not be accepted as the same batch")
	}
	// The admitted jobs really download with the login.
	for _, j := range a.state.Jobs {
		j.Status = "downloading"
		a.download(context.Background(), j)
		f, _ := a.paths(j)
		got, e := os.ReadFile(f)
		if e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
			t.Fatal("batch download failed", j.Name, e, j.Status, j.Error)
		}
	}
	for _, r := range l.all() {
		if !strings.HasSuffix(r, wantAuth("bob", "s3cretPASS")) {
			t.Fatal("request without the login", r)
		}
	}
}

func TestBatchWithSavedLoginRefusals(t *testing.T) {
	a := credTestApp(t)
	v, _ := a.credentialStore().Add("https://files.example", "bob", []byte("longenough"))
	mixed := []BatchAdmissionEntry{{"https://files.example/a.zip", "a.zip"}, {"https://other.example/b.zip", "b.zip"}}
	if _, e := admitWithLogin(a, mixed, "req-m", v.ID, false); e == nil {
		t.Fatal("one link outside the origin must refuse the whole batch")
	}
	ok := []BatchAdmissionEntry{{"https://files.example/a.zip", "a.zip"}}
	if _, e := admitWithLogin(a, ok, "req-b", v.ID, true); e == nil {
		t.Fatal("browser-origin batch must not carry a login")
	}
	if _, e := admitWithLogin(a, []BatchAdmissionEntry{{"http://files.example/a.zip", "a.zip"}}, "req-h", v.ID, false); e == nil {
		t.Fatal("http must be refused")
	}
	if _, e := admitWithLogin(a, ok, "req-u", "nope", false); e == nil {
		t.Fatal("unknown login must be refused")
	}
	if len(a.state.Jobs) != 0 {
		t.Fatal("refused batches must create nothing", len(a.state.Jobs))
	}
	// No login: old behavior, any https or http link.
	if _, e := admitWithLogin(a, mixed, "req-plain", "", false); e != nil {
		t.Fatal("no-login batch must keep working", e)
	}
	for _, j := range a.state.Jobs {
		if j.CredentialID != "" {
			t.Fatal("no-login batch must not get a login")
		}
	}
}
