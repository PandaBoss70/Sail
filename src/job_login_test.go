package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestJobLoginRecoveryIsExplicitSameJobAndOriginBound(t *testing.T) {
	loginRetryEnabled = true
	defer func() { loginRetryEnabled = false }()
	a := credTestApp(t)
	v, _ := a.credentialStore().Add("https://files.example", "bob", []byte("longenough"))
	other, _ := a.credentialStore().Add("https://other.example", "bob", []byte("longenough"))
	mk := func(id, req, errText, status string) *Job {
		j := &Job{ID: id, URL: "https://files.example/a.zip", Name: id + ".zip", Status: status, Error: errText, RequestID: req, QueueID: "main"}
		a.state.Jobs = append(a.state.Jobs, j)
		return j
	}
	ok := mk("ok1", "", authRefusedMessage, "error")
	browser := mk("br1", "browser-1", authRefusedMessage, "error")
	plain := mk("pl1", "", "server returned HTTP 404; retry with a fresh direct link", "error")
	n := len(a.state.Jobs)
	for _, bad := range []map[string]interface{}{
		{"LoginRetryID": browser.ID, "Credential": v.ID},
		{"LoginRetryID": plain.ID, "Credential": v.ID},
		{"LoginRetryID": ok.ID, "Credential": other.ID},
		{"LoginRetryID": ok.ID},
		{"LoginRetryID": "nope", "Credential": v.ID},
	} {
		if w := repairRequest(t, a, "job-login", bad); w.Code == 200 {
			t.Fatal("must refuse", bad)
		}
	}
	if ok.CredentialID != "" || ok.Status != "error" || browser.CredentialID != "" || plain.CredentialID != "" {
		t.Fatal("a refused request changed a job")
	}
	if w := repairRequest(t, a, "job-login", map[string]interface{}{"LoginRetryID": ok.ID, "Credential": v.ID}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if ok.CredentialID != v.ID || ok.Status != "queued" || ok.Error != "" || len(a.state.Jobs) != n {
		t.Fatal("same job must be re-queued with the login and no new job", len(a.state.Jobs), n)
	}
}

func TestJobLoginUsesFreshStageAndKeepsOldBytes(t *testing.T) {
	loginRetryEnabled = true
	defer func() { loginRetryEnabled = false }()
	a := credTestApp(t)
	v, _ := a.credentialStore().Add("https://files.example", "bob", []byte("longenough"))
	for _, name := range []string{"partial", "segment", "dir"} {
		j := &Job{ID: "pj-" + name, URL: "https://files.example/a.zip", Name: name + ".zip", Status: "error", Error: authRefusedMessage, QueueID: "main", ETag: `"strong"`, Modified: "Wed, 21 Oct 2015 07:28:00 GMT", Done: 10, Total: 100, Segments: []ConnectionInfo{{Index: 1}}}
		a.state.Jobs = append(a.state.Jobs, j)
		_, oldPart := a.paths(j)
		os.MkdirAll(filepath.Dir(oldPart), 0o700)
		switch name {
		case "partial":
			os.WriteFile(oldPart, []byte("0123456789"), 0o600)
		case "segment":
			os.WriteFile(oldPart+".segment-0", []byte("x"), 0o600)
		default:
			os.Mkdir(oldPart, 0o700)
		}
		if w := repairRequest(t, a, "job-login", map[string]interface{}{"LoginRetryID": j.ID, "Credential": v.ID}); w.Code != 200 {
			t.Fatal(name, w.Code, w.Body.String())
		}
		_, newPart := a.paths(j)
		if newPart == oldPart || j.StageSalt == "" || j.ETag != "" || j.Modified != "" || j.Done != 0 || j.Segments != nil {
			t.Fatal("must start on a fresh stage with cleared validators:", name, newPart, oldPart)
		}
		if _, e := os.Lstat(newPart); !os.IsNotExist(e) {
			t.Fatal("fresh stage must not exist yet")
		}
		switch name {
		case "partial":
			if b, _ := os.ReadFile(oldPart); string(b) != "0123456789" {
				t.Fatal("old bytes must be kept")
			}
		case "segment":
			if _, e := os.Stat(oldPart + ".segment-0"); e != nil {
				t.Fatal("old segment must be kept")
			}
		}
		// a second retry gets yet another name
		first := j.StageSalt
		j.Status, j.Error = "error", authRefusedMessage
		repairRequest(t, a, "job-login", map[string]interface{}{"LoginRetryID": j.ID, "Credential": v.ID})
		if j.StageSalt == first {
			t.Fatal("each retry needs a new stage name")
		}
	}
}

func TestSegmentDetectionSurvivesBracketedFolders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Movies [2024]*?")
	if e := os.MkdirAll(dir, 0o700); e != nil {
		t.Skip("folder name not supported here:", e)
	}
	part := filepath.Join(dir, ".sail-x.part")
	os.WriteFile(part+".segment-0", []byte("abc"), 0o600)
	segs, e := segmentFiles(part)
	if e != nil || len(segs) != 1 {
		t.Fatal(segs, e)
	}
	// Windows opens names case-insensitively, so a differently cased segment name must count too.
	os.WriteFile(part+".SEGMENT-1", []byte("d"), 0o600)
	os.WriteFile(filepath.Join(dir, ".SAIL-X.PART.Segment-2"), []byte("e"), 0o600)
	if segs, e := segmentFiles(part); e != nil || len(segs) != 3 {
		t.Fatal("mixed-case segments must be seen:", segs, e)
	}
	a := credTestApp(t)
	j := &Job{ID: "x", URL: "https://files.example/a.zip", Name: "a.zip", Folder: dir, Status: "error", QueueID: "main"}
	if has, e := a.jobHasPartialBytes(j); e != nil || !has {
		t.Fatal("job-login guard must see segments in a bracketed folder", has, e)
	}
	if segs, e := segmentFiles(filepath.Join(t.TempDir(), "missing", ".sail-y.part")); e != nil || len(segs) != 0 {
		t.Fatal("missing folder has no segments", segs, e)
	}
}

func TestLoginRetryTransferStartsFromZeroOnFreshStageAndKeepsOldBytes(t *testing.T) {
	data := bytes.Repeat([]byte("retry-login-0123456789-"), 250000) // 5.7 MB: ordinary jobs would use parallel ranges
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/big.bin", "rt", v.ID)
	j.LoginRetryGuard = true
	j.ETag, j.Modified, j.Done = `"e2e"`, "Tue, 14 Nov 2023 22:13:20 GMT", 3
	// Bytes from an earlier, differently authorised attempt sit at the unsalted name and at a stale salted name.
	_, plain := a.paths(j)
	os.MkdirAll(filepath.Dir(plain), 0o700)
	os.WriteFile(plain, []byte("OLD"), 0o600)
	j.StageSalt = "-stale"
	_, stale := a.paths(j)
	os.WriteFile(stale, []byte("STALE"), 0o600)
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	final, _ := a.paths(j)
	got, e := os.ReadFile(final)
	if e != nil || !bytes.Equal(got, data) {
		t.Fatal("published file must be exactly the server bytes", e, len(got))
	}
	for path, want := range map[string]string{plain: "OLD", stale: "STALE"} {
		if b, _ := os.ReadFile(path); string(b) != want {
			t.Fatal("earlier bytes must be kept untouched:", path)
		}
	}
	if j.StageSalt == "-stale" {
		t.Fatal("the attempt must mint a new stage name")
	}
	for _, r := range l.all() {
		if strings.Contains(r, "bytes=") || strings.Contains(r, "If-Range") {
			t.Fatal("a login retry must not send a Range:", r)
		}
	}
	if n := len(l.all()); n < 1 {
		t.Fatal("no request seen")
	}
}

func TestLoginRetryFailedAttemptEmptiesOwnStageThroughHandleOnly(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 100000)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		w.WriteHeader(200)
		w.Write(data[:5000]) // connection ends early
	}))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/f.bin", "rf", v.ID)
	j.LoginRetryGuard = true
	a.download(context.Background(), j)
	if j.Status == "complete" {
		t.Fatal("short body must not complete")
	}
	_, part := a.paths(j)
	if st, e := os.Lstat(part); e != nil || st.Size() != 0 {
		t.Fatal("own stage should remain as an emptied file:", e)
	}
	first := j.StageSalt
	a.download(context.Background(), j)
	if j.StageSalt == first {
		t.Fatal("each attempt needs its own stage name")
	}
}

func TestLoginRetryPublishFailureKeepsCompleteBody(t *testing.T) {
	data := bytes.Repeat([]byte("keep-me-0123456789-"), 5000)
	var final string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		os.WriteFile(final, []byte("owner file"), 0o600) // appears while the body is downloading
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	}))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/k.bin", "kp", v.ID)
	j.LoginRetryGuard = true
	final, _ = a.paths(j)
	os.MkdirAll(filepath.Dir(final), 0o700)
	a.download(context.Background(), j)
	if j.Status == "complete" {
		t.Fatal("must not complete over an existing file")
	}
	if b, _ := os.ReadFile(final); string(b) != "owner file" {
		t.Fatal("existing file changed")
	}
	_, part := a.paths(j)
	if b, e := os.ReadFile(part); e != nil || !bytes.Equal(b, data) {
		t.Fatal("the finished download must stay in the stage:", e, len(b), j.Status, j.Error)
	}
}

// The whole recovery path: a download refused with 401, then the explicit job-login request over the HTTP handler, then the
// same job transfers with the login on a fresh stage, while the bytes from the refused attempt stay where they were.
func TestLoginRetryRouteToTransferEndToEnd(t *testing.T) {
	loginRetryEnabled = true
	defer func() { loginRetryEnabled = false }()
	data := bytes.Repeat([]byte("e2e-route-0123456789-"), 100000)
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/big.bin", "e2e", "")
	a.download(context.Background(), j)
	if j.Status != "error" || j.Error != authRefusedMessage {
		t.Fatal("the first attempt must be refused:", j.Status, j.Error)
	}
	// Preexisting state from the refused attempt: validators, progress, a stage name and a partial file on it.
	j.ETag, j.Modified, j.Done, j.Total = `"old-etag"`, "Tue, 14 Nov 2023 22:13:20 GMT", 12345, 99999
	j.Segments = []ConnectionInfo{{Index: 1}}
	j.StageSalt = "-oldstage"
	_, oldStage := a.paths(j)
	os.MkdirAll(filepath.Dir(oldStage), 0o700)
	os.WriteFile(oldStage, []byte("KEEP"), 0o600)
	if w := repairRequest(t, a, "job-login", map[string]interface{}{"LoginRetryID": j.ID, "Credential": v.ID}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if j.Status != "queued" || j.CredentialID != v.ID || !j.LoginRetryGuard {
		t.Fatal(j.Status, j.CredentialID, j.LoginRetryGuard)
	}
	if j.StageSalt == "-oldstage" || !strings.HasPrefix(j.StageSalt, "-") || len(j.StageSalt) < 17 {
		t.Fatal("the retry must get a fresh random stage name:", j.StageSalt)
	}
	if j.ETag != "" || j.Modified != "" || j.Done != 0 || j.Segments != nil || j.Total != -1 {
		t.Fatal("validators and progress must be reset", j.ETag, j.Modified, j.Done, j.Segments, j.Total)
	}
	_, newStage := a.paths(j)
	if newStage == oldStage {
		t.Fatal("the new stage path must differ from the old one")
	}
	before := len(l.all())
	a.download(context.Background(), j)
	if len(l.conds()) <= before {
		t.Fatal("the retry sent no request")
	}
	for _, r := range l.all()[before:] {
		if strings.Contains(r, "bytes=") {
			t.Fatal("the retry must not send a Range:", r)
		}
	}
	for _, c := range l.conds()[before:] {
		if c != "If-Range= If-Match= If-None-Match= If-Modified-Since= If-Unmodified-Since=" {
			t.Fatal("the retry must not validate against the old attempt:", c)
		}
	}
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	final, _ := a.paths(j)
	if got, e := os.ReadFile(final); e != nil || !bytes.Equal(got, data) {
		t.Fatal("published bytes differ", e)
	}
	if b, _ := os.ReadFile(oldStage); string(b) != "KEEP" {
		t.Fatal("bytes from the refused attempt must be kept at the old stage name")
	}
}

// Each gate of the handler is checked alone: the job is otherwise a valid refused, Sail-started download.
func TestJobLoginEachGateRefusesAloneAndLeavesTheJobUntouched(t *testing.T) {
	loginRetryEnabled = true
	defer func() { loginRetryEnabled = false }()
	a := credTestApp(t)
	v, _ := a.credentialStore().Add("https://files.example", "bob", []byte("longenough"))
	for name, mutate := range map[string]func(*Job){
		"running":         func(j *Job) { j.Running = true },
		"status queued":   func(j *Job) { j.Status = "queued" },
		"status complete": func(j *Job) { j.Status = "complete" },
		"browser request": func(j *Job) { j.RequestID = "browser-1" },
		"video":           func(j *Job) { j.IsVideo = true },
		"portable public": func(j *Job) { j.PortablePublicOnly = true },
		"other error":     func(j *Job) { j.Error = "server returned HTTP 404; retry with a fresh direct link" },
	} {
		j := &Job{ID: "g-" + strings.ReplaceAll(name, " ", "-"), URL: "https://files.example/a.zip", Name: "g.zip", Status: "error", Error: authRefusedMessage, QueueID: "main", ETag: `"e"`, Done: 7, Total: 70, StageSalt: "-keep"}
		mutate(j)
		a.state.Jobs = append(a.state.Jobs, j)
		saved := *j
		if w := repairRequest(t, a, "job-login", map[string]interface{}{"LoginRetryID": j.ID, "Credential": v.ID}); w.Code == 200 {
			t.Fatal("must refuse:", name)
		}
		if j.CredentialID != "" || j.Status != saved.Status || j.StageSalt != "-keep" || j.ETag != `"e"` || j.Done != 7 || j.LoginRetryGuard {
			t.Fatal("a refused request changed the job:", name)
		}
	}
	// control: the same job with nothing wrong is accepted
	ok := &Job{ID: "g-ok", URL: "https://files.example/a.zip", Name: "g.zip", Status: "error", Error: authRefusedMessage, QueueID: "main"}
	a.state.Jobs = append(a.state.Jobs, ok)
	if w := repairRequest(t, a, "job-login", map[string]interface{}{"LoginRetryID": ok.ID, "Credential": v.ID}); w.Code != 200 {
		t.Fatal("control must be accepted", w.Code, w.Body.String())
	}
}
