package main

import "testing"

// pendingEntry adds a pending direct download with its own request id, so two entries can share a destination.
func pendingEntry(t *testing.T, a *App, reqID, folder, name string) *Job {
	t.Helper()
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/" + reqID, "Name": name, "RequestID": reqID})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	j := a.state.Jobs[len(a.state.Jobs)-1]
	j.Folder = folder
	return j
}

// A destination another entry holds: refused with no choice, and the entry is left alone.
func TestDestinationHeldByAnotherEntryIsRefused(t *testing.T) {
	a := testApp(t)
	f := t.TempDir()
	first := pendingEntry(t, a, "first-file", f, "file.zip")
	second := pendingEntry(t, a, "second-file", f, "file.zip")
	if !a.jobReservesDestination(first, f+"/file.zip") {
		t.Fatalf("first does not hold the destination: %v", a.jobReservedDestinations(first))
	}
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": second.ID, "Action": "queue", "Name": "file.zip", "Folder": f})
	if w.Code == 200 {
		t.Fatal("took a destination another entry holds")
	}
	if first.Status != "pending" || second.Status != "pending" {
		t.Fatalf("first %s second %s", first.Status, second.Status)
	}
	// Keep both: the numbered name is free, and the other entry keeps its own.
	got, err := a.suggestUnusedFilename(second.ID, f, "file.zip")
	if err != nil || got != "file (1).zip" {
		t.Fatalf("suggested %q %v", got, err)
	}
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": second.ID, "Action": "queue", "Name": got, "Folder": f})
	if w.Code != 200 || second.Status != "queued" || first.Status != "pending" {
		t.Fatal(w.Body.String())
	}
}

// Overwrite: the entry that has not started gives up the destination.
func TestOverwriteTakesTheDestinationFromAnEntryThatHasNotStarted(t *testing.T) {
	a := testApp(t)
	f := t.TempDir()
	first := pendingEntry(t, a, "first-file", f, "file.zip")
	second := pendingEntry(t, a, "second-file", f, "file.zip")
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": second.ID, "Action": "queue", "Name": "file.zip", "Folder": f, "Overwrite": true})
	if w.Code != 200 || second.Status != "queued" {
		t.Fatal(w.Code, w.Body.String())
	}
	if first.Status != "canceled" || first.Decision != "cancel" {
		t.Fatalf("first %s/%s", first.Status, first.Decision)
	}
	if a.overwriteOnce {
		t.Fatal("overwrite flag must not stay on")
	}
}

// Overwrite never touches a destination another entry is still writing to.
func TestOverwriteRefusesADestinationAnotherEntryIsDownloading(t *testing.T) {
	a := testApp(t)
	f := t.TempDir()
	first := pendingEntry(t, a, "first-file", f, "file.zip")
	first.Status = "downloading"
	first.Running = true
	second := pendingEntry(t, a, "second-file", f, "file.zip")
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": second.ID, "Action": "queue", "Name": "file.zip", "Folder": f, "Overwrite": true})
	if w.Code == 200 {
		t.Fatal("replaced the destination of a running entry")
	}
	if first.Status != "downloading" || !first.Running {
		t.Fatal("the running entry was changed")
	}
	if second.Status != "pending" {
		t.Fatalf("second %s", second.Status)
	}
}
