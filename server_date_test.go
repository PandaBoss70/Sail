package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestServerDateParser(t *testing.T) {
	for _, raw := range []string{"", "not-a-date", "Tue, 15 Nov 1960 08:12:31 GMT", "Sat, 15 Nov 2300 08:12:31 GMT"} {
		if _, ok := parseServerDate(raw); ok {
			t.Fatal(raw)
		}
	}
	v, ok := parseServerDate("Sun, 06 Nov 1994 08:49:37 GMT")
	if !ok || v.Unix() != 784111777 {
		t.Fatal(v, ok)
	}
}
func TestServerDateVerifiedStage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native platform verification separate")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "stage")
	os.WriteFile(path, []byte("verified"), 0600)
	sum, n, e := fileDigest(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	receipt := &FilePublishReceipt{Size: n, SHA256: sum}
	raw := "Sun, 06 Nov 1994 08:49:37 GMT"
	if e = setVerifiedStageServerDate(context.Background(), path, raw, receipt); e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(path)
	want, _ := parseServerDate(raw)
	if !st.ModTime().Equal(want) {
		t.Fatal(st.ModTime())
	}
	b, _ := os.ReadFile(path)
	if string(b) != "verified" {
		t.Fatal("changed bytes")
	}
	os.WriteFile(path, []byte("replaced"), 0600)
	st, _ = os.Stat(path)
	before := st.ModTime()
	if setVerifiedStageServerDate(context.Background(), path, raw, receipt) == nil {
		t.Fatal("different bytes accepted")
	}
	st, _ = os.Stat(path)
	if !st.ModTime().Equal(before) {
		t.Fatal("changed replacement date")
	}
	link := filepath.Join(dir, "link")
	os.Symlink(path, link)
	if setVerifiedStageServerDate(context.Background(), link, raw, receipt) == nil {
		t.Fatal("symlink accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if setVerifiedStageServerDate(ctx, path, raw, receipt) == nil {
		t.Fatal("cancel ignored")
	}
}

func TestServerDateAppEnginesAndMissingMetadata(t *testing.T) {
	for _, mode := range []string{"direct", "fixed", "dynamic"} {
		for _, valid := range []bool{true, false} {
			t.Run(fmt.Sprint(mode, valid), func(t *testing.T) {
				data := bytes.Repeat([]byte("serverdate"), 150000)
				date := time.Date(1994, 11, 6, 8, 49, 37, 0, time.UTC)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("ETag", `"date"`)
					modified := time.Time{}
					if valid {
						modified = date
					}
					http.ServeContent(w, r, "file", modified, bytes.NewReader(data))
				}))
				defer server.Close()
				a := testApp(t)
				a.state.MaxConnections = 4
				if mode == "direct" {
					a.state.MaxConnections = 1
				}
				j := &Job{ID: randomID(8), URL: server.URL, Name: "file.bin", Folder: t.TempDir(), Status: "paused", PreserveServerDate: true}
				a.state.Jobs = []*Job{j}
				if mode == "dynamic" {
					if e := a.prepareDynamicJob(j); e != nil {
						t.Fatal(e)
					}
				}
				j.Status = "downloading"
				j.Running = true
				a.download(context.Background(), j)
				final, _ := a.paths(j)
				body, e := os.ReadFile(final)
				if e != nil || !bytes.Equal(body, data) || j.Status != "complete" {
					t.Fatal(j.Status, j.Error, e)
				}
				st, _ := os.Stat(final)
				if valid {
					if !st.ModTime().Equal(date) || j.ServerDateWarning != "" {
						t.Fatal(mode, st.ModTime(), j.ServerDateWarning)
					}
				} else if j.ServerDateWarning == "" {
					t.Fatal("missing date silently ignored")
				}
			})
		}
	}
}

func TestServerDateHardlinkStageRefusedWithoutChangingOtherName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stage")
	os.WriteFile(path, []byte("safe"), 0600)
	sum, n, _ := fileDigest(context.Background(), path)
	other := path + ".other"
	os.Link(path, other)
	before, _ := os.Stat(other)
	if setVerifiedStageServerDate(context.Background(), path, "Sun, 06 Nov 1994 08:49:37 GMT", &FilePublishReceipt{Size: n, SHA256: sum}) == nil {
		t.Fatal("multi-link stage accepted")
	}
	after, _ := os.Stat(other)
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("changed other name")
	}
}

func TestServerDateCapturedPolicyAndSettingsRollback(t *testing.T) {
	a := testApp(t)
	w := httptest.NewRecorder()
	a.prepareDownload(w, "https://example.test/old", "old.bin", "")
	if a.state.Jobs[0].PreserveServerDate {
		t.Fatal("default on")
	}
	if e := a.savePreserveServerDate(true); e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	a.prepareDownload(w, "https://example.test/new", "new.bin", "")
	if !a.state.Jobs[1].PreserveServerDate || a.state.Jobs[0].PreserveServerDate {
		t.Fatal("not captured")
	}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if a.savePreserveServerDate(false) == nil || !a.state.PreserveServerDate {
		t.Fatal("save failure changed policy")
	}
}

func TestServerDateCopiesLegacyStageAndRecoversOnlyOwnStage(t *testing.T) {
	a := testApp(t)
	source := filepath.Join(t.TempDir(), "part")
	os.WriteFile(source, []byte("safe"), 0600)
	original, _ := os.Stat(source)
	other := source + ".other"
	os.Link(source, other)
	j := &Job{ID: randomID(8), Status: "downloading", PreserveServerDate: true, ServerDate: "Sun, 06 Nov 1994 08:49:37 GMT"}
	a.state.Jobs = []*Job{j}
	final := filepath.Join(t.TempDir(), "final")
	if e := a.publishFile(context.Background(), j, source, final); e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(other)
	if !st.ModTime().Equal(original.ModTime()) {
		t.Fatal("source hardlink affected")
	}
	st, _ = os.Stat(final)
	want, _ := parseServerDate(j.ServerDate)
	if !st.ModTime().Equal(want) {
		t.Fatal("new private stage date not set")
	}
	stage := filepath.Join(t.TempDir(), "recovery-stage")
	os.WriteFile(stage, []byte("safe"), 0600)
	sum, n, _ := fileDigest(context.Background(), stage)
	final2 := stage + ".final"
	j.Status = "downloading"
	j.PublishReceipt = &FilePublishReceipt{Staged: stage, Source: stage, Final: final2, SHA256: sum, Size: n}
	ok, e := a.recoverPublished(context.Background(), j)
	if !ok || e != nil {
		t.Fatal(ok, e)
	}
	st, _ = os.Stat(final2)
	if !st.ModTime().Equal(want) {
		t.Fatal("recovery stage date not set")
	}
}

func TestServerDateHTTPRequiresFreshCAS(t *testing.T) {
	a := testApp(t)
	token := a.settingsTokens()["server-date"]
	for _, check := range []struct {
		token string
		value bool
		want  int
	}{{"", true, 400}, {token, true, 200}, {token, false, 409}} {
		payload, _ := json.Marshal(map[string]interface{}{"PreserveServerDate": check.value, "ExpectedSettingsToken": check.token})
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/server-date", bytes.NewReader(payload))
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != check.want {
			t.Fatal(w.Code, check.want, w.Body.String())
		}
	}
	if !a.state.PreserveServerDate {
		t.Fatal("stale update changed policy")
	}
}

func TestServerDatePreexistingFinalNeverPatched(t *testing.T) {
	a := testApp(t)
	stage := filepath.Join(t.TempDir(), "stage")
	os.WriteFile(stage, []byte("safe"), 0600)
	final := stage + ".final"
	os.WriteFile(final, []byte("safe"), 0600)
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	os.Chtimes(final, old, old)
	sum, n, _ := fileDigest(context.Background(), stage)
	j := &Job{ID: randomID(8), Status: "downloading", PreserveServerDate: true, ServerDate: "Sun, 06 Nov 1994 08:49:37 GMT", PublishReceipt: &FilePublishReceipt{Source: stage, Staged: stage, Final: final, SHA256: sum, Size: n}}
	a.state.Jobs = []*Job{j}
	if ok, e := a.recoverPublished(context.Background(), j); !ok || e != nil {
		t.Fatal(ok, e)
	}
	st, _ := os.Stat(final)
	if !st.ModTime().Equal(old) {
		t.Fatal("existing final date changed")
	}
}
