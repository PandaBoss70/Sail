package main

import (
	"path/filepath"
	"testing"
)

func TestRememberFolderOnlyAcceptedDecision(t *testing.T) {
	a := testApp(t)
	initial := a.state.Folder
	custom := filepath.Join(t.TempDir(), "chosen")
	j := prepareTest(t, a, "first.zip")
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Folder": custom, "Name": "first.zip", "QueueID": "main"})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if a.state.LastDownloadFolder != custom || a.state.Folder != initial {
		t.Fatal("last folder/default conflict")
	}
	a2, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if a2.nextDownloadFolder() != custom {
		t.Fatal("last location lost on restart")
	}
	j2 := prepareTest(t, a, "second.zip")
	if j2.Folder != custom {
		t.Fatal("new review did not remember location")
	}
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j2.ID, "Action": "cancel", "Folder": filepath.Join(t.TempDir(), "not-selected")})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if a.state.LastDownloadFolder != custom {
		t.Fatal("cancel changed folder preference")
	}
}
