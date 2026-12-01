package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSailCLIParserAndEndpoint(t *testing.T) {
	for _, args := range [][]string{{"add", "--url", "https://example.test/file"}, {"add", "--url", "https://example.test/file", "--mode", "queue", "--name", "a.bin"}, {"start-queue", "--queue", "main"}} {
		if _, e := parseSailCLI(args); e != nil {
			t.Fatal(args, e)
		}
	}
	for _, args := range [][]string{{}, {"add"}, {"add", "--url", "https://u:p@example.test/file"}, {"add", "--url", "https://example.test/file", "--mode", "silent"}, {"start-queue", "--url", "https://example.test"}, {"shutdown"}, {"add", "--url", "https://example.test", "extra"}} {
		if _, e := parseSailCLI(args); e == nil {
			t.Fatal(args)
		}
	}
	good := "http://127.0.0.1:12345/" + strings.Repeat("a", 48) + "/"
	if _, e := validateSailEndpoint(good); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"", strings.Replace(good, "127.0.0.1", "localhost", 1), strings.Replace(good, "http:", "https:", 1), good + "?x", good + "#x", strings.Replace(good, ":12345", ":0", 1), strings.Replace(good, ":12345", ":012345", 1), strings.Replace(good, "aaaa", "%61aaa", 1), strings.Replace(good, "127.0.0.1", "u:p@127.0.0.1", 1)} {
		if _, e := validateSailEndpoint(bad); e == nil {
			t.Fatal(bad)
		}
	}
}
func cliAPIFixture(t *testing.T, a *App, c sailCLICommand) (*httptest.ResponseRecorder, sailCLIReply) {
	t.Helper()
	data, _ := json.Marshal(c)
	r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/cli-control", bytes.NewReader(data))
	w := httptest.NewRecorder()
	a.sailCLIAPI(w, r)
	var result sailCLIReply
	json.Unmarshal(w.Body.Bytes(), &result)
	return w, result
}
func TestSailCLIServerPrepareReviewQueueAndPendingFailure(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	w, result := cliAPIFixture(t, a, sailCLICommand{Action: "add", URL: "https://example.test/a", Name: "a.bin", Folder: folder, QueueID: "main", Mode: "review"})
	if w.Code != 200 || result.ID == "" {
		t.Fatal(w.Code, result)
	}
	j := a.state.Jobs[0]
	if j.Status != "pending" || j.Folder != folder || j.Source != "Sail command line" {
		t.Fatal(j)
	}
	w, result = cliAPIFixture(t, a, sailCLICommand{Action: "add", URL: "https://example.test/b", Name: "b.bin", Folder: folder, QueueID: "main", Mode: "queue"})
	if w.Code != 200 || a.state.Jobs[1].Status != "queued" || !a.state.Jobs[1].BatchHeld {
		t.Fatal(w.Code, result)
	}
	os.WriteFile(filepath.Join(folder, "collision.bin"), []byte("keep"), 0600)
	w, result = cliAPIFixture(t, a, sailCLICommand{Action: "add", URL: "https://example.test/c", Name: "collision.bin", Folder: folder, QueueID: "main", Mode: "start-queue"})
	if w.Code != 400 || result.ID == "" || a.state.Jobs[2].Status != "pending" {
		t.Fatal(w.Code, result)
	}
	w, result = cliAPIFixture(t, a, sailCLICommand{Action: "start-queue", QueueID: "main"})
	if w.Code != 200 || !a.queueByID("main").Running {
		t.Fatal(w.Code, result)
	}
}
func TestSailCLIClientNoRedirectAndNoSecretLeak(t *testing.T) {
	var followed bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			followed = true
		}
		w.Header().Set("Location", "/redirect")
		w.WriteHeader(302)
		w.Write([]byte("not JSON"))
	}))
	defer server.Close()
	_, e := sendSailCLI(context.Background(), server.URL+"/"+strings.Repeat("b", 48)+"/", sailCLICommand{Action: "start-queue"})
	if e == nil || strings.Contains(e.Error(), strings.Repeat("b", 48)) || followed {
		t.Fatal(e, followed)
	}
}

func TestSailCLIHelpAllLocalesAndNoEndpointNeeded(t *testing.T) {
	for _, code := range []string{"ar", "en", "zh-CN", "es", "fr", "pt", "hi", "ru", "la", "es-419", "de"} {
		t.Setenv("SAIL_CLI_LANGUAGE", code)
		var out, errOut bytes.Buffer
		if exit := runSailCLI([]string{"help"}, &out, &errOut); exit != 0 || out.Len() == 0 || !strings.Contains(out.String(), "--sail-control") {
			t.Fatal(code, exit, out.String(), errOut.String())
		}
	}
}

func TestSailCLIQueueOnlyPreservesAlreadyRunningQueue(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.Running = true
	a.state.QueuePaused = false
	other := &Job{ID: "other", Name: "other.bin", URL: "https://example.test/other", Status: "queued", QueueID: "main", Folder: t.TempDir()}
	a.state.Jobs = []*Job{other}
	w, _ := cliAPIFixture(t, a, sailCLICommand{Action: "add", URL: "https://example.test/new", Name: "new.bin", Folder: t.TempDir(), Mode: "queue", QueueID: "main"})
	if w.Code != 200 || !q.Running || a.state.QueuePaused || other.Status != "queued" || other.BatchHeld || !a.state.Jobs[1].BatchHeld {
		t.Fatal("queue-only changed other dispatch", w.Code)
	}

}

func TestSailCLISaveFailureAndAdmission(t *testing.T) {
	a := testApp(t)
	a.queueByID("main").Running = false
	a.state.QueuePaused = true
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w, _ := cliAPIFixture(t, a, sailCLICommand{Action: "add", URL: "https://example.test/file", Mode: "review"})
	if w.Code == 200 || len(a.state.Jobs) != 0 {
		t.Fatal("failed save admitted entry")
	}
	w, _ = cliAPIFixture(t, a, sailCLICommand{Action: "start-queue"})
	if w.Code == 200 || a.queueByID("main").Running {
		t.Fatal("failed queue save changed state")
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
}

func TestSailCLIRejectsUntrustedReplies(t *testing.T) {
	for _, payload := range []string{`{"Status":"external user content","ID":"0123456789abcdef"}`, `{"Status":"Download accepted","ID":"not-an-id"}`, strings.Repeat("a", 16385)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(payload)) }))
		_, e := sendSailCLI(context.Background(), server.URL+"/"+strings.Repeat("c", 48)+"/", sailCLICommand{Action: "start-queue"})
		server.Close()
		if e == nil || strings.Contains(e.Error(), payload) {
			t.Fatal("untrusted reply accepted", e)
		}
	}
}

func TestSailCLIDiagnosticAndHelpCatalogCoverage(t *testing.T) {
	body, e := os.ReadFile("cli_control.go")
	if e != nil {
		t.Fatal(e)
	}
	pattern := regexp.MustCompile(`(?:errors.New|say)\("([^"\n]+)"\)`)
	for _, code := range []string{"ar", "en", "zh-CN", "es", "fr", "pt", "hi", "ru", "la", "es-419", "de"} {
		raw, e := os.ReadFile(filepath.Join("locales", code+".json"))
		if e != nil {
			t.Fatal(e)
		}
		var catalog map[string]string
		if json.Unmarshal(raw, &catalog) != nil {
			t.Fatal(code)
		}
		for _, m := range pattern.FindAllStringSubmatch(string(body), -1) {
			if catalog[m[1]] == "" {
				t.Fatal(code, m[1])
			}
		}
	}
}

func TestSailCLIHTTPRouteGuard(t *testing.T) {
	a := testApp(t)
	payload := `{"Action":"add","URL":"https://example.test/file","Mode":"review"}`
	for _, bad := range []string{"header", "origin", "host", "token"} {
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/cli-control", strings.NewReader(payload))
		r.Header.Set("X-Sail", "1")
		switch bad {
		case "header":
			r.Header.Del("X-Sail")
		case "origin":
			r.Header.Set("Origin", "https://foreign.test")
		case "host":
			r.Host = "foreign.test"
		case "token":
			r.URL.Path = "/wrong/cli-control"
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code == 200 || len(a.state.Jobs) != 0 {
			t.Fatal("guard failed", bad, w.Code)
		}
	}
}

func TestSailCLIAddStartQueueReleasesHeldAndSchedule(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.StartAt = 9999999999
	q.Running = false
	other := &Job{ID: "other", Status: "queued", QueueID: "main", BatchHeld: true, BatchReleaseScheduled: true}
	a.state.Jobs = []*Job{other}
	w, _ := cliAPIFixture(t, a, sailCLICommand{Action: "add", URL: "https://example.test/file", Folder: t.TempDir(), Mode: "start-queue"})
	if w.Code != 200 || !q.Running || q.StartAt != 0 || other.BatchHeld || other.BatchReleaseScheduled {
		t.Fatal("add/start-queue differs from explicit queue start", w.Code)
	}
}

func TestSailCLIStartQueueDecisionSaveFailureRestoresAll(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.StartAt = 9999999999
	q.Running = false
	q.Recurring = &QueueRecurringPolicy{Enabled: true, NextAt: 9999999999999}
	a.state.QueuePaused = true
	other := &Job{ID: "other", Status: "queued", QueueID: "main", BatchHeld: true, BatchReleaseScheduled: true}
	pending := &Job{ID: "pending", Status: "pending", QueueID: "main", Folder: t.TempDir(), Name: "file.bin", URL: "https://example.test/file"}
	a.state.Jobs = []*Job{other, pending}
	last := a.state.LastDownloadFolder
	folder := t.TempDir()
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w := httptest.NewRecorder()
	a.decideDownloadQueueEffect(w, pending.ID, "start", folder, pending.Name, 0, "main", false, true)
	if w.Code == 200 || pending.Status != "pending" || q.Running || !a.state.QueuePaused || q.StartAt != 9999999999 || q.Recurring == nil || !q.Recurring.Enabled || !other.BatchHeld || !other.BatchReleaseScheduled || a.state.LastDownloadFolder != last {
		t.Fatal("decision save did not roll back queue and job", w.Code, pending.Status)
	}
}
