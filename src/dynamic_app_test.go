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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppDynamicOptInActualDownloadAndLegacyIsolation(t *testing.T) {
	a := testApp(t)
	payload := bytes.Repeat([]byte("app-dynamic"), 120000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	folder := t.TempDir()
	j := &Job{ID: randomID(8), URL: server.URL, Name: "file.bin", Folder: folder, Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	j.Status = "downloading"
	j.Running = true
	a.download(context.Background(), j)
	if j.Status != "complete" || j.Error != "" {
		t.Fatal(j.Status, j.Error)
	}
	got, _ := os.ReadFile(filepath.Join(folder, j.Name))
	if !bytes.Equal(got, payload) {
		t.Fatal("App final differs")
	}
	_, legacy := a.paths(j)
	if _, e := os.Stat(legacy); !os.IsNotExist(e) {
		t.Fatal("legacy partial mutated")
	}
	value, e := readDynamicWorkspaceManifest(j.Dynamic.Manifest)
	if e != nil || value.Publication == nil || !value.Publication.Complete {
		t.Fatal(e)
	}
	for _, part := range value.Checkpoint.Parts {
		if _, e = os.Stat(dynamicPartPath(value.Directory, part.ID)); !os.IsNotExist(e) {
			t.Fatal("parts not cleaned", e)
		}
	}
}

func TestAppDynamicCompletedManifestFinishesWithoutNetwork(t *testing.T) {
	a := testApp(t)
	path, final, _ := publicationFixture(t)
	if _, e := publishPersistentDynamic(context.Background(), path, final); e != nil {
		t.Fatal(e)
	}
	value, _ := readDynamicWorkspaceManifest(path)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(500) }))
	defer server.Close()
	j := &Job{ID: randomID(8), URL: server.URL, Name: filepath.Base(final), Folder: filepath.Dir(final), Status: "downloading", Running: true, Dynamic: &dynamicJobBinding{Version: 1, Manifest: path, Directory: value.Directory, Final: final}}
	a.state.Jobs = []*Job{j}
	value.PlannedFinal = final
	if e := saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	a.download(context.Background(), j)
	if j.Status != "complete" || hits.Load() != 0 {
		t.Fatal(j.Status, j.Error, hits.Load())
	}
}

func TestAppDynamicRefusesLegacyPartialAndCapturesOnlyExplicitJob(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: "http://example.invalid/file", Name: "file.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	_, part := a.paths(j)
	os.WriteFile(part, []byte("old"), 0600)
	if e := a.prepareDynamicJob(j); e == nil || j.Dynamic != nil {
		t.Fatal("legacy part migrated")
	}
	got, _ := os.ReadFile(part)
	if string(got) != "old" {
		t.Fatal("legacy part changed")
	}
}

func TestAppDynamicCancelResumeAndCrashRecovery(t *testing.T) {
	a := testApp(t)
	payload := bytes.Repeat([]byte("app-recover"), 150000)
	var slow atomic.Bool
	slow.Store(true)
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		if r.Method == "HEAD" {
			http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
			return
		}
		rec := httptest.NewRecorder()
		rec.Header().Set("ETag", `"v1"`)
		http.ServeContent(rec, r, "a", time.Time{}, bytes.NewReader(payload))
		for key, values := range rec.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(rec.Code)
		body := rec.Body.Bytes()
		for len(body) > 0 {
			n := 32768
			if n > len(body) {
				n = len(body)
			}
			if _, e := w.Write(body[:n]); e != nil {
				return
			}
			body = body[n:]
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case started <- struct{}{}:
			default:
			}
			if slow.Load() {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
	}))
	defer server.Close()
	j := &Job{ID: randomID(8), URL: server.URL, Name: "payload.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.Status = "downloading"
	j.Running = true
	done := make(chan struct{})
	go func() { a.download(ctx, j); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no range started")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		files, _ := filepath.Glob(filepath.Join(j.Dynamic.Directory, "*.part"))
		hasBytes := false
		for _, path := range files {
			if stat, e := os.Stat(path); e == nil && stat.Size() > 0 {
				hasBytes = true
			}
		}
		if hasBytes {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no local bytes")
		}
		time.Sleep(time.Millisecond)
	}
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel stuck")
	}
	if j.Status != "paused" {
		t.Fatal(j.Status, j.Error)
	}
	value, e := readDynamicWorkspaceManifest(j.Dynamic.Manifest)
	if e != nil {
		t.Fatal(e)
	}
	var path string
	for _, part := range value.Checkpoint.Parts {
		if part.Size > 0 {
			path = dynamicPartPath(value.Directory, part.ID)
			break
		}
	}
	if path == "" {
		t.Fatal("no retained prefix")
	}
	original, _ := os.ReadFile(path)
	f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.Write([]byte("crashtail"))
	f.Close()
	slow.Store(false)
	if _, e = recoverDynamicWorkspace(context.Background(), j.Dynamic.Manifest, filepath.Join(t.TempDir(), "recovery")); e != nil {
		t.Fatal(e)
	}
	j.Status = "downloading"
	j.Running = true
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	got, _ := os.ReadFile(j.Dynamic.Final)
	if !bytes.Equal(got, payload) {
		t.Fatal("resumed final differs")
	}
	got, _ = os.ReadFile(path)
	if !bytes.Equal(got, append(original, []byte("crashtail")...)) {
		t.Fatal("original changed")
	}
}

func TestAppDynamicCompletionSaveFailureKeepsPartsForRestart(t *testing.T) {
	a := testApp(t)
	path, final, payload := publicationFixture(t)
	value, e := publishPersistentDynamic(context.Background(), path, final)
	if e != nil {
		t.Fatal(e)
	}
	value.PlannedFinal = final
	if e = saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	j := &Job{ID: randomID(8), URL: "http://invalid.invalid", Name: filepath.Base(final), Folder: filepath.Dir(final), Status: "downloading", Running: true, Dynamic: &dynamicJobBinding{Version: 1, Manifest: path, Directory: value.Directory, Final: final}}
	a.state.Jobs = []*Job{j}
	savedDir := a.dir
	a.dir = filepath.Join(t.TempDir(), "not-folder")
	os.WriteFile(a.dir, []byte("blocked"), 0600)
	a.download(context.Background(), j)
	if j.Status != "error" {
		t.Fatal(j.Status, j.Error)
	}
	if e = verifyDynamicSeals(context.Background(), value.Directory, value.Checkpoint); e != nil {
		t.Fatal("cleanup before App save", e)
	}
	a.dir = savedDir
	j.Status = "downloading"
	j.Running = true
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	got, _ := os.ReadFile(final)
	if !bytes.Equal(got, payload) {
		t.Fatal("final changed")
	}
}

func TestAppDynamicRemovalRefusesDroppingReferences(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: "http://example.invalid/file", Name: "file.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	if e := a.removeEntries(j.ID, false); e == nil {
		t.Fatal("dynamic binding dropped")
	}
	if len(a.state.Jobs) != 1 || a.state.Jobs[0].Dynamic == nil {
		t.Fatal("references lost")
	}
}

func TestAppDynamicInitialEmbeddedCredentialsNoRequest(t *testing.T) {
	a := testApp(t)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer server.Close()
	raw := strings.Replace(server.URL, "http://", "http://user:secret@", 1)
	j := &Job{ID: randomID(8), URL: raw, Name: "file.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e == nil {
		t.Fatal("credential URL captured")
	}
	if j.Dynamic != nil || hits.Load() != 0 {
		t.Fatal(j.Status, j.Error, hits.Load())
	}
}

func TestAppDynamicMaintenanceRequiresFreshTokenAndStoppedJob(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: "http://example.invalid/a", Name: "a.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	response := repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "enable"})
	if response.Code != 409 {
		t.Fatal(response.Code, response.Body.String())
	}
	token := dynamicJobToken(j)
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "enable", "ExpectedSettingsToken": token})
	if response.Code != 200 || j.Dynamic == nil {
		t.Fatal(response.Code, response.Body.String())
	}
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "inspect", "ExpectedSettingsToken": token})
	if response.Code != 409 {
		t.Fatal("stale accepted", response.Code)
	}
	j.Status = "complete"
	if e := a.queueAction("clear-completed", ""); e != nil {
		t.Fatal(e)
	}
	if len(a.state.Jobs) != 1 {
		t.Fatal("clear completed dropped dynamic refs")
	}
}

func TestAppDynamicCleanupFailurePreservesDeliveredComplete(t *testing.T) {
	a := testApp(t)
	path, final, payload := publicationFixture(t)
	value, e := publishPersistentDynamic(context.Background(), path, final)
	if e != nil {
		t.Fatal(e)
	}
	value.PlannedFinal = final
	saveDynamicWorkspaceManifest(path, value)
	part := value.Checkpoint.Parts[0]
	os.WriteFile(dynamicPartPath(value.Directory, part.ID), []byte("foreign"), 0600)
	j := &Job{ID: randomID(8), URL: "http://invalid.invalid", Name: filepath.Base(final), Folder: filepath.Dir(final), Status: "downloading", Running: true, Dynamic: &dynamicJobBinding{Version: 1, Manifest: path, Directory: value.Directory, Final: final}}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.Status != "complete" || j.CleanupWarning == "" || j.RetryAt != 0 {
		t.Fatal(j.Status, j.Error, j.CleanupWarning)
	}
	got, _ := os.ReadFile(final)
	if !bytes.Equal(got, payload) {
		t.Fatal("delivered final changed")
	}
	got, _ = os.ReadFile(dynamicPartPath(value.Directory, part.ID))
	if string(got) != "foreign" {
		t.Fatal("foreign part deleted")
	}
}

func TestAppDynamicAllRemovalPathsAndDetachRetainReferences(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: "http://example.invalid/a", Name: "a.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	binding := *j.Dynamic
	if e := a.bulkJobs([]string{j.ID}, "remove"); e == nil {
		t.Fatal("bulk dropped refs")
	}
	j.Status = "complete"
	if e := a.queueAction("clear-completed", ""); e != nil {
		t.Fatal(e)
	}
	if len(a.state.Jobs) != 1 {
		t.Fatal("clear dropped refs")
	}
	if e := a.detachDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	if len(a.state.DynamicArchives) != 1 || a.state.DynamicArchives[0].Binding != binding {
		t.Fatal("detached refs not archived")
	}
	if e := a.bulkJobs([]string{j.ID}, "remove"); e != nil {
		t.Fatal(e)
	}
	if len(a.state.Jobs) != 0 || len(a.state.DynamicArchives) != 1 {
		t.Fatal("archive lost")
	}
}

func TestAppDynamicCompletedCannotAbandonAndMaintenanceTokenConsumed(t *testing.T) {
	a := testApp(t)
	path, final, _ := publicationFixture(t)
	value, e := publishPersistentDynamic(context.Background(), path, final)
	if e != nil {
		t.Fatal(e)
	}
	value.PlannedFinal = final
	saveDynamicWorkspaceManifest(path, value)
	j := &Job{ID: randomID(8), Name: filepath.Base(final), Folder: filepath.Dir(final), Status: "complete", Dynamic: &dynamicJobBinding{Version: 1, Manifest: path, Directory: value.Directory, Final: final}}
	a.state.Jobs = []*Job{j}
	token := dynamicJobToken(j)
	response := repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "abandon-publication", "ExpectedSettingsToken": token})
	if response.Code != 400 {
		t.Fatal("completed abandon", response.Code)
	}
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "cleanup", "ExpectedSettingsToken": token})
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "cleanup", "ExpectedSettingsToken": token})
	if response.Code != 409 {
		t.Fatal("stale maintenance token reused", response.Code)
	}
	after, e := readDynamicWorkspaceManifest(path)
	if e != nil || after.Publication == nil || !after.Publication.Complete {
		t.Fatal("completion binding lost", e)
	}
}

func TestAppDynamicArchiveRestoreAndExplicitForget(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: "http://example.invalid/a", Name: "a.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	if e := a.detachDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	if e := a.removeEntries(j.ID, false); e != nil {
		t.Fatal(e)
	}
	record := a.state.DynamicArchives[0]
	response := repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-restore", "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 200 || len(a.state.Jobs) != 1 || a.state.Jobs[0].Dynamic == nil || a.state.Jobs[0].URL != j.URL || len(a.state.DynamicArchives) != 0 {
		t.Fatal(response.Code, response.Body.String())
	}
	restored := a.state.Jobs[0]
	if e := a.detachDynamicJob(restored); e != nil {
		t.Fatal(e)
	}
	record = a.state.DynamicArchives[0]
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-forget", "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 400 {
		t.Fatal("unconfirmed forget", response.Code)
	}
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-forget", "Parent": j.ID, "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 200 || len(a.state.DynamicArchives) != 0 {
		t.Fatal(response.Code, response.Body.String())
	}
}

func TestAppDynamicArchiveRestoreCollisionBusyAndScheduleNormalization(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: "http://example.invalid/a", Name: "a.bin", Folder: t.TempDir(), Status: "paused", RetryAt: 123, ScheduledAt: 456, BatchReleaseScheduled: true}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	if e := a.detachDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	a.removeEntries(j.ID, false)
	record := a.state.DynamicArchives[0]
	other := &Job{ID: "other", Name: j.Name, Folder: j.Folder, Status: "paused"}
	a.state.Jobs = []*Job{other}
	response := repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-restore", "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 400 || len(a.state.DynamicArchives) != 1 {
		t.Fatal("reservation ignored", response.Code)
	}
	a.state.Jobs = nil
	a.state.DynamicArchives[0].Busy = true
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-forget", "Parent": j.ID, "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 409 {
		t.Fatal("busy archive forgotten", response.Code)
	}
	a.state.DynamicArchives[0].Busy = false
	response = repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-restore", "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	restored := a.state.Jobs[0]
	if restored.Status != "paused" || restored.RetryAt != 0 || restored.ScheduledAt != 0 || restored.BatchReleaseScheduled || !restored.BatchHeld {
		t.Fatal("restore autoarmed job")
	}
}

type blockingDynamicResponse struct {
	*httptest.ResponseRecorder
	entered, release chan struct{}
}

func (w *blockingDynamicResponse) Write(data []byte) (int, error) {
	select {
	case w.entered <- struct{}{}:
	default:
	}
	<-w.release
	return w.ResponseRecorder.Write(data)
}
func TestAppDynamicArchiveInspectionReservationPreventsConcurrentForget(t *testing.T) {
	a := testApp(t)
	path, final, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(path)
	j := &Job{ID: randomID(8), Name: filepath.Base(final), Folder: filepath.Dir(final), Status: "paused", Dynamic: &dynamicJobBinding{Version: 1, Manifest: path, Directory: value.Directory, Final: final}}
	a.state.Jobs = []*Job{j}
	if e := a.detachDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	record := a.state.DynamicArchives[0]
	body, _ := json.Marshal(map[string]string{"ID": j.ID, "Action": "archive-inspect", "ExpectedSettingsToken": settingsToken(record)})
	request := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/dynamic-job", bytes.NewReader(body))
	request.Header.Set("X-Sail", "1")
	writer := &blockingDynamicResponse{httptest.NewRecorder(), make(chan struct{}, 1), make(chan struct{})}
	done := make(chan struct{})
	go func() { a.handler(writer, request); close(done) }()
	select {
	case <-writer.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("inspect did not reach response")
	}
	response := repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-forget", "Parent": j.ID, "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 409 {
		t.Fatal("concurrent archive mutation accepted", response.Code)
	}
	close(writer.release)
	<-done
	if writer.Code != 200 {
		t.Fatal(writer.Code, writer.Body.String())
	}
}

func TestAppDynamicArchiveRestoreRefusesForeignExistingFinal(t *testing.T) {
	a := testApp(t)
	path, final, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(path)
	j := &Job{ID: randomID(8), Name: filepath.Base(final), Folder: filepath.Dir(final), Status: "paused", Dynamic: &dynamicJobBinding{Version: 1, Manifest: path, Directory: value.Directory, Final: final}}
	a.state.Jobs = []*Job{j}
	a.detachDynamicJob(j)
	a.removeEntries(j.ID, false)
	os.MkdirAll(filepath.Dir(final), 0700)
	os.WriteFile(final, []byte("foreign"), 0600)
	record := a.state.DynamicArchives[0]
	response := repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": j.ID, "Action": "archive-restore", "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 400 || len(a.state.Jobs) != 0 || len(a.state.DynamicArchives) != 1 {
		t.Fatal(response.Code, response.Body.String())
	}
	got, _ := os.ReadFile(final)
	if string(got) != "foreign" {
		t.Fatal("foreign final changed")
	}
}

func TestAppDynamicMeasuredTrafficIsSeparateFromDurableProgress(t *testing.T) {
	a := testApp(t)
	payload := bytes.Repeat([]byte("telemetry"), 1024*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := httptest.NewRecorder()
		recorder.Header().Set("ETag", `"stats"`)
		http.ServeContent(recorder, r, "stats", time.Time{}, bytes.NewReader(payload))
		for k, values := range recorder.Header() {
			w.Header()[k] = values
		}
		w.WriteHeader(recorder.Code)
		if r.Method == "HEAD" {
			return
		}
		body := recorder.Body.Bytes()
		for len(body) > 0 {
			n := 32768
			if n > len(body) {
				n = len(body)
			}
			if _, e := w.Write(body[:n]); e != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			body = body[n:]
			time.Sleep(12 * time.Millisecond)
		}
	}))
	defer server.Close()
	j := &Job{ID: randomID(8), URL: server.URL, Name: "traffic.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	j.Running = true
	j.Status = "downloading"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { a.download(ctx, j); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	seen := false
	for time.Now().Before(deadline) {
		a.mu.Lock()
		stats := j.DynamicNetwork
		if stats != nil && stats.Active > 0 && j.SpeedKnown && j.Speed > 0 {
			if stats.Active > stats.Slots || stats.Received < j.Done || j.ResumeEvidence != "validated" {
				a.mu.Unlock()
				t.Fatal("invalid measured telemetry")
			}
			seen = true
		}
		a.mu.Unlock()
		if seen {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if !seen {
		t.Fatal("no real traffic sample observed")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.DynamicNetwork != nil || j.Speed != 0 {
		t.Fatal("stale terminal network telemetry")
	}
	value, e := readDynamicWorkspaceManifest(j.Dynamic.Manifest)
	if e != nil {
		t.Fatal(e)
	}
	var confirmed int64
	for _, part := range value.Checkpoint.Parts {
		confirmed += part.Size
	}
	if j.Done != confirmed {
		t.Fatal("network bytes advanced durable progress", j.Done, confirmed)
	}
}

func TestAppDynamicFinalizingClearsNetworkTelemetry(t *testing.T) {
	a := testApp(t)
	j := &Job{Status: "downloading", Dynamic: &dynamicJobBinding{}, Speed: 42, SpeedKnown: true, ETA: 1, DynamicNetwork: &dynamicNetworkStats{Received: 100, Active: 0, Slots: 4, Validated: true}}
	if e := a.beginFinalizing(context.Background(), j); e != nil {
		t.Fatal(e)
	}
	if j.Status != "finalizing" || j.Speed != 0 || j.SpeedKnown || j.DynamicNetwork != nil || j.ETA != -1 {
		t.Fatal("stale finalizing network data")
	}
}

func TestAppDynamicCapturedProxyAndServerConnectionCount(t *testing.T) {
	payload := bytes.Repeat([]byte("proxydynamic"), 150000)
	for _, connections := range []int{1, 4} {
		t.Run(fmt.Sprint(connections), func(t *testing.T) {
			var ranges, heads atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !r.URL.IsAbs() || r.URL.Host != "dynamic-origin.invalid" {
					t.Error("proxy routing", r.URL)
				}
				if r.Method == "HEAD" {
					heads.Add(1)
				} else {
					ranges.Add(1)
					if r.Header.Get("Range") == "" {
						t.Error("range missing")
					}
				}
				w.Header().Set("ETag", `"proxy-dynamic"`)
				http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
			}))
			defer proxy.Close()
			a := testApp(t)
			a.state.MaxConnections = 8
			a.state.ConnectionRules = []ConnectionRule{{Host: "dynamic-origin.invalid", Connections: connections}}
			j := &Job{ID: randomID(8), Name: "proxy.bin", URL: "http://dynamic-origin.invalid/file", Folder: t.TempDir(), Status: "paused", Proxy: DownloadProxy{Mode: "manual", URL: proxy.URL}}
			a.state.Jobs = []*Job{j}
			if e := a.prepareDynamicJob(j); e != nil {
				t.Fatal(e)
			}
			j.Running = true
			j.Status = "downloading"
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Status, j.Error)
			}
			got, _ := os.ReadFile(j.Dynamic.Final)
			if !bytes.Equal(got, payload) || heads.Load() != 1 || ranges.Load() != int32(connections) {
				t.Fatal("captured proxy/count mismatch", heads.Load(), ranges.Load())
			}
		})
	}
}

func TestAppDynamicOptInRetryPolicyHTTPBoundaries(t *testing.T) {
	payload := bytes.Repeat([]byte("dynamic-retry"), 100000)
	for _, probeFail := range []bool{false, true} {
		for _, status := range []int{403, 429, 500, 502, 503, 504} {
			t.Run(fmt.Sprintf("%v-%d", probeFail, status), func(t *testing.T) {
				var failing atomic.Bool
				failing.Store(true)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if failing.Load() && (probeFail || r.Method != "HEAD") {
						w.WriteHeader(status)
						return
					}
					w.Header().Set("ETag", `"app-retry"`)
					http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
				}))
				defer server.Close()
				a := testApp(t)
				a.state.MaxConnections = 1
				j := &Job{ID: randomID(8), Name: "retry.bin", Folder: t.TempDir(), URL: server.URL, Status: "paused", RetryPolicy: &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}}
				a.state.Jobs = []*Job{j}
				if e := a.prepareDynamicJob(j); e != nil {
					t.Fatal(e)
				}
				j.Status = "downloading"
				j.Running = true
				a.download(context.Background(), j)
				shouldRetry := status == 502 || status == 503 || status == 504
				if (j.RetryAt > 0) != shouldRetry || j.Status != "error" {
					t.Fatal(status, j.Status, j.Error, j.RetryAt)
				}
				if !shouldRetry {
					return
				}
				failing.Store(false)
				j.Status = "downloading"
				j.Running = true
				a.download(context.Background(), j)
				if j.Status != "complete" {
					t.Fatal("retry did not finish", j.Error)
				}
				got, _ := os.ReadFile(j.Dynamic.Final)
				if !bytes.Equal(got, payload) {
					t.Fatal("retry final mismatch")
				}
			})
		}
	}
}

func TestAppDynamicDefaultPolicyDoesNotAutoRetry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer server.Close()
	a := testApp(t)
	j := &Job{ID: randomID(8), Name: "retry.bin", Folder: t.TempDir(), URL: server.URL, Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	j.Status = "downloading"
	j.Running = true
	a.download(context.Background(), j)
	if j.RetryAt != 0 || j.RetryCount != 0 || j.Status != "error" {
		t.Fatal("unapproved automatic retry", j)
	}
}

func TestAppDynamicScheduledRetryRunsCapturedJobInQueue(t *testing.T) {
	payload := bytes.Repeat([]byte("queued-retry"), 100000)
	var failing atomic.Bool
	failing.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("ETag", `"queued-retry"`)
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	a := testApp(t)
	a.state.MaxConnections = 1
	j := &Job{ID: randomID(8), Name: "queue.bin", Folder: t.TempDir(), URL: server.URL, Status: "paused", QueueID: "main", RetryPolicy: &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	j.Status = "downloading"
	j.Running = true
	a.download(context.Background(), j)
	if j.RetryAt == 0 {
		t.Fatal("not armed")
	}
	a.state.Queues = []*DownloadQueue{{ID: "main", Running: false, Concurrent: 1}}
	a.state.QueuePaused = true
	j.RetryAt = time.Now().Add(-time.Second).Unix()
	a.startReadyJobs()
	if j.Running {
		t.Fatal("retry escaped held queue")
	}
	failing.Store(false)
	a.state.Queues[0].Running = true
	a.state.QueuePaused = false
	a.startReadyJobs()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		running, status, err := j.Running, j.Status, j.Error
		a.mu.Unlock()
		if !running {
			if status != "complete" {
				t.Fatal(status, err)
			}
			got, _ := os.ReadFile(j.Dynamic.Final)
			if !bytes.Equal(got, payload) {
				t.Fatal("queued retry differs")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("queued retry did not finish")
}

func TestAppDynamicIncompleteResponseRetriesOnlyWithPolicy(t *testing.T) {
	payload := bytes.Repeat([]byte("truncated"), 150000)
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"truncated"`)
				recorder := httptest.NewRecorder()
				recorder.Header().Set("ETag", `"truncated"`)
				http.ServeContent(recorder, r, "file", time.Time{}, bytes.NewReader(payload))
				for k, values := range recorder.Header() {
					w.Header()[k] = values
				}
				w.WriteHeader(recorder.Code)
				if r.Method != "HEAD" {
					body := recorder.Body.Bytes()
					w.Write(body[:len(body)/2])
				}
			}))
			defer server.Close()
			a := testApp(t)
			a.state.MaxConnections = 1
			j := &Job{ID: randomID(8), Name: "truncated.bin", Folder: t.TempDir(), URL: server.URL, Status: "paused"}
			if enabled {
				j.RetryPolicy = &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}
			}
			a.state.Jobs = []*Job{j}
			if e := a.prepareDynamicJob(j); e != nil {
				t.Fatal(e)
			}
			j.Status = "downloading"
			j.Running = true
			a.download(context.Background(), j)
			if j.Status != "error" || (j.RetryAt > 0) != enabled {
				t.Fatal(j.Status, j.Error, j.RetryAt)
			}
			value, e := readDynamicWorkspaceManifest(j.Dynamic.Manifest)
			if e != nil {
				t.Fatal(e)
			}
			if value.Checkpoint.Parts[0].Size <= 0 || value.Checkpoint.Parts[0].Size >= int64(len(payload)) {
				t.Fatal("truncated confirmed prefix lost")
			}
		})
	}
}
