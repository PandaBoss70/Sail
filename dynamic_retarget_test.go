package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDynamicRetargetPlanIdempotentAndPublicationRefusal(t *testing.T) {
	manifest, oldFinal, payload := publicationFixture(t)
	value, e := readDynamicWorkspaceManifest(manifest)
	if e != nil {
		t.Fatal(e)
	}
	value.PlannedFinal = oldFinal
	if e = saveDynamicWorkspaceManifest(manifest, value); e != nil {
		t.Fatal(e)
	}
	newFinal := filepath.Join(t.TempDir(), "new.bin")
	for i := 0; i < 2; i++ {
		if e = retargetPersistentDynamicPlan(manifest, oldFinal, newFinal); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = publishPersistentDynamic(context.Background(), manifest, newFinal); e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(newFinal)
	if e != nil || string(got) != string(payload) {
		t.Fatal(e)
	}
	if e = retargetPersistentDynamicPlan(manifest, newFinal, filepath.Join(t.TempDir(), "third.bin")); e == nil {
		t.Fatal("retargeted completed publication")
	}
	if _, e = os.Stat(oldFinal); !os.IsNotExist(e) {
		t.Fatal("old path created")
	}
}

func TestDynamicRetargetPlanForeignCollisionLeavesPlan(t *testing.T) {
	manifest, oldFinal, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(manifest)
	value.PlannedFinal = oldFinal
	saveDynamicWorkspaceManifest(manifest, value)
	newFinal := filepath.Join(t.TempDir(), "foreign.bin")
	os.WriteFile(newFinal, []byte("foreign"), 0600)
	if e := retargetPersistentDynamicPlan(manifest, oldFinal, newFinal); e == nil {
		t.Fatal("foreign accepted")
	}
	after, e := readDynamicWorkspaceManifest(manifest)
	if e != nil || after.PlannedFinal != oldFinal {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(newFinal)
	if string(got) != "foreign" {
		t.Fatal("foreign changed")
	}
	if e = retargetPersistentDynamicPlan(manifest, "wrong", filepath.Join(t.TempDir(), "free.bin")); e == nil {
		t.Fatal("stale old plan accepted")
	}
}

func TestAppDynamicRetargetReconcilesCommittedIntentAndRefusesCancel(t *testing.T) {
	a := testApp(t)
	manifest, oldFinal, payload := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(manifest)
	value.PlannedFinal = oldFinal
	saveDynamicWorkspaceManifest(manifest, value)
	newFinal := filepath.Join(t.TempDir(), "chosen.bin")
	j := &Job{ID: randomID(8), URL: "http://example.invalid", Name: filepath.Base(oldFinal), Folder: filepath.Dir(oldFinal), Status: "paused", Dynamic: &dynamicJobBinding{Version: 1, Manifest: manifest, Directory: value.Directory, Final: oldFinal, PendingFinal: newFinal}}
	a.state.Jobs = []*Job{j}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	if e := retargetPersistentDynamicPlan(manifest, oldFinal, newFinal); e != nil {
		t.Fatal(e)
	}
	if e := a.cancelDynamicRetarget(j); e == nil {
		t.Fatal("cancel after manifest commit accepted")
	}
	blocked := a.dir
	a.dir = filepath.Join(t.TempDir(), "blocked")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if e := a.retargetDynamicJob(j, newFinal); e == nil {
		t.Fatal("save failure accepted")
	}
	a.dir = blocked
	if j.Dynamic.Final != oldFinal || j.Dynamic.PendingFinal != newFinal {
		t.Fatal("save failure lost reconciliation intent")
	}
	if e := a.retargetDynamicJob(j, newFinal); e != nil {
		t.Fatal(e)
	}
	if j.Dynamic.Final != newFinal || j.Dynamic.PendingFinal != "" || j.Name != "chosen.bin" || j.Folder != filepath.Dir(newFinal) {
		t.Fatal("App plan not reconciled")
	}
	if _, e := publishPersistentDynamic(context.Background(), manifest, j.Dynamic.Final); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(newFinal)
	if string(got) != string(payload) {
		t.Fatal("wrong final")
	}
}

func TestAppDynamicRetargetCancelOnlyUncommittedIntent(t *testing.T) {
	a := testApp(t)
	manifest, oldFinal, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(manifest)
	value.PlannedFinal = oldFinal
	saveDynamicWorkspaceManifest(manifest, value)
	newFinal := filepath.Join(t.TempDir(), "new.bin")
	j := &Job{ID: randomID(8), Name: filepath.Base(oldFinal), Folder: filepath.Dir(oldFinal), Dynamic: &dynamicJobBinding{Version: 1, Manifest: manifest, Directory: value.Directory, Final: oldFinal, PendingFinal: newFinal}}
	a.state.Jobs = []*Job{j}
	if e := a.cancelDynamicRetarget(j); e != nil {
		t.Fatal(e)
	}
	if j.Dynamic.PendingFinal != "" || j.Dynamic.Final != oldFinal {
		t.Fatal("cancel changed final")
	}
	after, _ := readDynamicWorkspaceManifest(manifest)
	if after.PlannedFinal != oldFinal {
		t.Fatal("cancel mutated manifest")
	}
}

func TestAppDynamicRetargetBeforeInitialization(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: "http://example.invalid", Name: "old.bin", Folder: t.TempDir(), Status: "paused"}
	a.state.Jobs = []*Job{j}
	if e := a.prepareDynamicJob(j); e != nil {
		t.Fatal(e)
	}
	newFinal := filepath.Join(t.TempDir(), "new.bin")
	if e := a.retargetDynamicJob(j, newFinal); e != nil {
		t.Fatal(e)
	}
	if j.Dynamic.Final != newFinal || j.Name != "new.bin" {
		t.Fatal("fresh plan mismatch")
	}
	if _, e := os.Stat(j.Dynamic.Manifest); !os.IsNotExist(e) {
		t.Fatal("fresh retarget created manifest")
	}
}

func TestAppDynamicRetargetAfterAbandonPreservesOldFinal(t *testing.T) {
	a := testApp(t)
	manifest, oldFinal, payload := publicationFixture(t)
	if _, e := publishPersistentDynamic(context.Background(), manifest, oldFinal); e != nil {
		t.Fatal(e)
	}
	value, _ := readDynamicWorkspaceManifest(manifest)
	j := &Job{ID: randomID(8), Name: filepath.Base(oldFinal), Folder: filepath.Dir(oldFinal), Status: "paused", Dynamic: &dynamicJobBinding{Version: 1, Manifest: manifest, Directory: value.Directory, Final: oldFinal}}
	a.state.Jobs = []*Job{j}
	if e := abandonPersistentDynamicPublication(context.Background(), manifest); e != nil {
		t.Fatal(e)
	}
	newFinal := filepath.Join(t.TempDir(), "new.bin")
	if e := a.retargetDynamicJob(j, newFinal); e != nil {
		t.Fatal(e)
	}
	if _, e := publishPersistentDynamic(context.Background(), manifest, newFinal); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{oldFinal, newFinal} {
		got, e := os.ReadFile(path)
		if e != nil || string(got) != string(payload) {
			t.Fatal("output changed", path, e)
		}
	}
	after, _ := readDynamicWorkspaceManifest(manifest)
	if len(after.RetainedPublications) != 1 || after.RetainedPublications[0].Final != oldFinal {
		t.Fatal("abandoned evidence lost")
	}
}

func TestAppDynamicPendingDestinationReservationBlocksAdmissionAndSuggestion(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	held := &Job{ID: randomID(8), Name: "old.bin", Folder: folder, Status: "paused", Dynamic: &dynamicJobBinding{PendingFinal: filepath.Join(folder, "chosen.bin")}}
	pending := &Job{ID: randomID(8), URL: "http://example.invalid/file", Name: "chosen.bin", Folder: folder, Status: "pending", Decision: "awaiting"}
	a.state.Jobs = []*Job{held, pending}
	if !a.jobReservesDestination(held, filepath.Join(folder, "chosen.bin")) {
		t.Fatal("pending path not reserved")
	}
	response := repairRequest(t, a, "decision", map[string]interface{}{"ID": pending.ID, "Action": "queue", "Name": "chosen.bin", "Folder": folder, "QueueID": "main"})
	suggestion, e := a.suggestUnusedFilename(pending.ID, folder, "chosen.bin")
	if e != nil || suggestion == "chosen.bin" {
		t.Fatal("suggestion ignored reserved destination", suggestion, e)
	}
	if response.Code != 400 || pending.Status != "pending" {
		t.Fatal("pending destination admitted", response.Code, response.Body.String())
	}
}

func TestAppDynamicPendingDestinationBlocksLegacyAddAndScheduler(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	a.state.Folder = folder
	held := &Job{ID: randomID(8), Name: "old.bin", Folder: folder, Status: "paused", Dynamic: &dynamicJobBinding{PendingFinal: filepath.Join(folder, "chosen.bin")}}
	a.state.Jobs = []*Job{held}
	response := repairRequest(t, a, "add", map[string]interface{}{"URL": "http://example.invalid/file", "Name": "chosen.bin"})
	if response.Code != 400 || len(a.state.Jobs) != 1 {
		t.Fatal("legacy add stole pending path", response.Code)
	}
	queued := &Job{ID: randomID(8), Name: "chosen.bin", Folder: folder, URL: "http://example.invalid/file", Status: "queued", QueueID: "main"}
	a.state.Jobs = append(a.state.Jobs, queued)
	a.state.Queues = []*DownloadQueue{{ID: "main", Running: true, Concurrent: 2}}
	a.state.QueuePaused = false
	a.startReadyJobs()
	if queued.Running || queued.Status != "error" {
		t.Fatal("scheduler started reserved output")
	}
}

func TestAppDynamicPendingDestinationBlocksArchiveRestore(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	dest := filepath.Join(folder, "chosen.bin")
	original := &Job{ID: randomID(8), Name: "chosen.bin", Folder: folder, URL: "http://example.invalid/file", Status: "paused"}
	a.state.Jobs = []*Job{original}
	if e := a.prepareDynamicJob(original); e != nil {
		t.Fatal(e)
	}
	if e := a.detachDynamicJob(original); e != nil {
		t.Fatal(e)
	}
	record := a.state.DynamicArchives[0]
	held := &Job{ID: randomID(8), Name: "old.bin", Folder: folder, Status: "paused", Dynamic: &dynamicJobBinding{PendingFinal: dest}}
	a.state.Jobs = []*Job{held}
	response := repairRequest(t, a, "dynamic-job", map[string]interface{}{"ID": original.ID, "Action": "archive-restore", "ExpectedSettingsToken": settingsToken(record)})
	if response.Code != 400 || len(a.state.DynamicArchives) != 1 || len(a.state.Jobs) != 1 {
		t.Fatal("archive stole pending path", response.Code, response.Body.String())
	}
}

func TestAppDynamicPendingDestinationBlocksAllDecisionActions(t *testing.T) {
	for _, action := range []string{"start", "queue", "schedule"} {
		t.Run(action, func(t *testing.T) {
			a := testApp(t)
			folder := t.TempDir()
			held := &Job{ID: randomID(8), Name: "old.bin", Folder: folder, Status: "paused", Dynamic: &dynamicJobBinding{PendingFinal: filepath.Join(folder, "chosen.bin")}}
			j := &Job{ID: randomID(8), Name: "chosen.bin", URL: "http://example.invalid/file", Folder: folder, Status: "pending", Decision: "awaiting"}
			a.state.Jobs = []*Job{held, j}
			response := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": action, "Name": "chosen.bin", "Folder": folder, "QueueID": "main", "At": time.Now().Add(time.Hour).Unix()})
			if response.Code != 400 || j.Status != "pending" {
				t.Fatal("decision stole pending path", action, response.Code)
			}
		})
	}
}

func TestAppDynamicCancelUncommittedRetargetAfterAbandon(t *testing.T) {
	a := testApp(t)
	manifest, oldFinal, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(manifest)
	j := &Job{ID: randomID(8), Name: filepath.Base(oldFinal), Folder: filepath.Dir(oldFinal), Status: "paused", Dynamic: &dynamicJobBinding{Version: 1, Manifest: manifest, Directory: value.Directory, Final: oldFinal, PendingFinal: filepath.Join(t.TempDir(), "new.bin")}}
	a.state.Jobs = []*Job{j}
	if e := a.cancelDynamicRetarget(j); e != nil {
		t.Fatal(e)
	}
	if j.Dynamic.PendingFinal != "" {
		t.Fatal("cancel stranded abandoned publication plan")
	}
}

func TestAppDynamicPendingDestinationBlocksBatch(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	a.state.Jobs = []*Job{{ID: randomID(8), Name: "old.bin", Folder: folder, Status: "paused", Dynamic: &dynamicJobBinding{PendingFinal: filepath.Join(folder, "chosen.bin")}}}
	_, e := a.admitBatch([]BatchAdmissionEntry{{URL: "http://example.invalid/file", Name: "chosen.bin"}}, "main", folder, "pendingbatch")
	if e == nil || len(a.state.Jobs) != 1 {
		t.Fatal("batch admitted pending destination")
	}
}

func TestAppDynamicPendingDestinationBlocksVideoDecision(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	held := &Job{ID: randomID(8), Name: "old.bin", Folder: folder, Status: "paused", Dynamic: &dynamicJobBinding{PendingFinal: filepath.Join(folder, "chosen.mp4")}}
	j := &Job{ID: randomID(8), Name: "chosen.mp4", VideoName: "chosen", VideoOutputExt: "mp4", IsVideo: true, URL: "http://example.invalid/video", Folder: folder, Status: "pending", Decision: "awaiting"}
	a.state.Jobs = []*Job{held, j}
	r := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "chosen.mp4", "Folder": folder, "QueueID": "main"})
	if r.Code != 400 || j.Status != "pending" {
		t.Fatal("video admitted pending destination", r.Code, r.Body.String())
	}
}

func TestAppDynamicPendingSchedulerRefusalSavedAndRollback(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			a := testApp(t)
			folder := t.TempDir()
			held := &Job{ID: randomID(8), Name: "old.bin", Folder: folder, Status: "paused", Dynamic: &dynamicJobBinding{PendingFinal: filepath.Join(folder, "chosen.bin")}}
			j := &Job{ID: randomID(8), Name: "chosen.bin", Folder: folder, URL: "http://example.invalid/file", Status: "queued", QueueID: "main"}
			a.state.Jobs = []*Job{held, j}
			a.state.Queues = []*DownloadQueue{{ID: "main", Running: true, Concurrent: 1}}
			a.state.QueuePaused = false
			if fail {
				a.dir = filepath.Join(t.TempDir(), "blocked")
				os.WriteFile(a.dir, []byte("x"), 0600)
			}
			a.startReadyJobs()
			if j.Running {
				t.Fatal("started collision")
			}
			if fail {
				if j.Status != "queued" {
					t.Fatal("save failure did not restore queued state")
				}
				return
			}
			raw, e := os.ReadFile(filepath.Join(a.dir, "state.json"))
			if e != nil {
				t.Fatal(e)
			}
			var saved State
			if e = json.Unmarshal(raw, &saved); e != nil {
				t.Fatal(e)
			}
			if saved.Jobs[1].Status != "error" || saved.Jobs[1].Error != "Destination is reserved by another download" {
				t.Fatal("refusal not durable")
			}
		})
	}
}

func TestAppDynamicRetargetIntentSurvivesActualReloadAndOfflineFinish(t *testing.T) {
	a := testApp(t)
	manifest, oldFinal, payload := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(manifest)
	value.PlannedFinal = oldFinal
	saveDynamicWorkspaceManifest(manifest, value)
	newFinal := filepath.Join(t.TempDir(), "after-reload.bin")
	j := &Job{ID: randomID(8), Name: filepath.Base(oldFinal), Folder: filepath.Dir(oldFinal), URL: "http://127.0.0.1:1/no-network", Status: "paused", Dynamic: &dynamicJobBinding{Version: 1, Manifest: manifest, Directory: value.Directory, Final: oldFinal, PendingFinal: newFinal}}
	a.state.Jobs = []*Job{j}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	if e := retargetPersistentDynamicPlan(manifest, oldFinal, newFinal); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	restored := b.state.Jobs[0]
	if restored.Dynamic.PendingFinal != newFinal {
		t.Fatal("intent lost on reload")
	}
	if e = b.retargetDynamicJob(restored, newFinal); e != nil {
		t.Fatal(e)
	}
	if _, e = publishPersistentDynamic(context.Background(), manifest, newFinal); e != nil {
		t.Fatal(e)
	}
	c, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	finalJob := c.state.Jobs[0]
	finalJob.Running = true
	finalJob.Status = "downloading"
	c.download(context.Background(), finalJob)
	if finalJob.Status != "complete" || finalJob.Dynamic.Final != newFinal || finalJob.Name != "after-reload.bin" {
		t.Fatal(finalJob.Status, finalJob.Error)
	}
	got, _ := os.ReadFile(newFinal)
	if string(got) != string(payload) {
		t.Fatal("reloaded final differs")
	}
}
