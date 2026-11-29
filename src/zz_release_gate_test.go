package main

import "testing"

func TestVTReleaseGateDefaultsOffAndRefuses(t *testing.T) {
	if vtReleaseApproved {
		t.Fatal("release default must be false")
	}
	a := testApp(t)
	if e := a.saveVirusMode("always"); e == nil {
		t.Error("mode must be refused")
	}
	if e := a.saveVirusMode("never"); e != nil {
		t.Error(e)
	}
	a.mu.Lock()
	if e := a.saveVTKey(vtKey2); e == nil {
		t.Error("key must be refused")
	}
	a.mu.Unlock()
	a.state.VirusCheckMode = "ask" // stale value from a development build
	j := &Job{ID: "g", URL: "https://files.example.org/a.bin", Name: "a.bin", Status: "queued", Folder: a.state.Folder, QueueID: "main"}
	a.state.Jobs = []*Job{j}
	if !a.virusGate(t.Context(), j) || j.Status != "paused" || j.VTDetail != "unavailable" {
		t.Errorf("stale mode must pause, got %s %s", j.Status, j.VTDetail)
	}
}

func TestVTReleaseGateYesRefusedNoPasses(t *testing.T) {
	a := testApp(t)
	a.state.VirusCheckMode = "ask"
	j := &Job{ID: "g", URL: "https://files.example.org/a.bin", Name: "a.bin", Status: "queued", Folder: a.state.Folder, QueueID: "main"}
	a.state.Jobs = []*Job{j}
	a.virusGate(t.Context(), j)
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.setVirusChoice(j.ID, "yes", j.URL); e == nil {
		t.Error("yes must be refused while unavailable")
	}
	if e := a.setVirusChoice(j.ID, "no", j.URL); e != nil {
		t.Error(e)
	}
}
