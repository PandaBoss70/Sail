package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncAPIOriginReviewCASAndNoPrivateReply(t *testing.T) {
	a := testApp(t)
	a.host = "127.0.0.1:18444"
	a.token = "testtoken"
	j := &Job{ID: "id", URL: "https://example.test/f", Name: "f", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	call := func(q interface{}, origin string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(q)
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/sync", bytes.NewReader(raw))
		r.Header.Set("X-Sail", "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, origin := range []string{"", "chrome-extension://abc", "https://other.test"} {
		w := call(map[string]interface{}{"Action": "review", "ID": "id"}, origin)
		if w.Code != 403 {
			t.Fatal("origin allowed", origin, w.Code)
		}
	}
	origin := "http://" + a.host
	w := call(map[string]interface{}{"Action": "review", "ID": "id"}, origin)
	var review map[string]string
	json.Unmarshal(w.Body.Bytes(), &review)
	if w.Code != 200 || review["Token"] == "" || len(review) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	q := map[string]interface{}{"Action": "capture", "ID": "id", "Enabled": true, "Token": review["Token"]}
	j.Name = "changed"
	if call(q, origin).Code != 400 || j.SyncCaptureRequested {
		t.Fatal("stale CAS accepted")
	}
	j.Name = "f"
	if w = call(q, origin); w.Code != 200 || !j.SyncCaptureRequested {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestSyncReviewInvalidatedByNetworkPolicyEdit(t *testing.T) {
	j := &Job{ID: "id", Status: "paused", URL: "https://example.test/f", Referrer: "https://example.test/from", Proxy: DownloadProxy{Mode: "direct"}}
	b := sailSyncVerifiedBaseline{}
	token := syncMemberToken(j, b)
	j.Referrer = "https://example.test/changed"
	if token == syncMemberToken(j, b) {
		t.Fatal("referrer edit not bound")
	}
	token = syncMemberToken(j, b)
	j.Proxy = DownloadProxy{Mode: "manual", URL: "http://localhost:8080"}
	if token == syncMemberToken(j, b) {
		t.Fatal("proxy edit not bound")
	}
}

func TestSyncCancelActionsDoNotCancelOnFailedSave(t *testing.T) {
	for _, action := range []string{"pause", "cancel", "cancel-check"} {
		a := testApp(t)
		a.host = "127.0.0.1:18444"
		j := &Job{ID: "id", Status: "complete", SyncCheckStatus: "checking"}
		a.state.Jobs = []*Job{j}
		canceled := false
		a.syncChecks = map[string]context.CancelFunc{"id": func() { canceled = true }}
		a.dir = filepath.Join(a.dir, "missing")
		var w *httptest.ResponseRecorder
		if action == "cancel-check" {
			raw, _ := json.Marshal(map[string]interface{}{"Action": action, "ID": j.ID, "Token": syncMemberToken(j, sailSyncVerifiedBaseline{})})
			r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/sync", bytes.NewReader(raw))
			r.Header.Set("X-Sail", "1")
			r.Header.Set("Origin", "http://"+a.host)
			w = httptest.NewRecorder()
			a.handler(w, r)
		} else {
			w = repairRequest(t, a, "job", map[string]interface{}{"ID": j.ID, "Action": action})
		}
		if w.Code != 400 || canceled || j.SyncCheckStatus != "checking" {
			t.Fatal("cancel escaped failed commit", action, w.Code, canceled, j.SyncCheckStatus)
		}
	}
}

func TestSyncCandidateAPIInventoryDiscardOriginAndOneUse(t *testing.T) {
	a := testApp(t)
	a.host = "127.0.0.1:18444"
	id := "sync-candidate-stage-" + strings.Repeat("d", 32)
	os.Mkdir(filepath.Join(a.dir, id), 0700)
	call := func(body map[string]interface{}, origin string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/sync", bytes.NewReader(raw))
		r.Header.Set("X-Sail", "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, action := range []string{"candidate-inventory", "candidate-discard-review", "candidate-discard", "candidate-run"} {
		for _, origin := range []string{"", "chrome-extension://x", "https://other.test"} {
			if w := call(map[string]interface{}{"Action": action, "ID": id}, origin); w.Code != 403 {
				t.Fatal(action, origin, w.Code)
			}
		}
	}
	good := "http://" + a.host
	w := call(map[string]interface{}{"Action": "candidate-discard-review", "ID": id}, good)
	var review syncCandidateDiscardReview
	if e := json.Unmarshal(w.Body.Bytes(), &review); e != nil || review.Token == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	wrong := map[string]interface{}{"Action": "candidate-discard", "ID": id, "Token": review.Token, "Confirmation": "wrong"}
	if result := call(wrong, good); result.Code != 400 || !strings.Contains(result.Body.String(), "not started") {
		t.Fatal(result.Body.String())
	}
	body := map[string]interface{}{"Action": "candidate-discard", "ID": id, "Token": review.Token, "Confirmation": id}
	if w = call(body, good); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call(body, good); w.Code != 400 {
		t.Fatal("discard replay accepted")
	}
	if w = call(map[string]interface{}{"Action": "candidate-run", "Token": "wrong"}, good); w.Code != 400 || !strings.Contains(w.Body.String(), "Candidate not started") {
		t.Fatal("stale run accepted")
	}
}
