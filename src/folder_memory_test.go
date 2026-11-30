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

func TestRecentFolderList(t *testing.T) {
	base := t.TempDir()
	var list []string
	for i := 0; i < 12; i++ {
		list = recentFoldersWith(list, filepath.Join(base, string(rune('a'+i))))
	}
	if len(list) != maxRecentFolders || list[0] != filepath.Join(base, "l") {
		t.Fatal("cap or order wrong", list)
	}
	list = recentFoldersWith(list, filepath.Join(base, "h"))
	if list[0] != filepath.Join(base, "h") || len(list) != maxRecentFolders {
		t.Fatal("repeat not moved to front")
	}
	n := 0
	for _, v := range list {
		if v == filepath.Join(base, "h") {
			n++
		}
	}
	if n != 1 {
		t.Fatal("duplicate kept")
	}
	if got := recentFoldersWith(list, "relative/dir"); len(got) != len(list) || got[0] != list[0] {
		t.Fatal("relative path accepted")
	}
}

func TestRecentFoldersFollowAcceptedDecisionOnly(t *testing.T) {
	a := testApp(t)
	one := filepath.Join(t.TempDir(), "one")
	two := filepath.Join(t.TempDir(), "two")
	for i, f := range []string{one, two} {
		j := prepareTest(t, a, []string{"a.zip", "b.zip"}[i])
		w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Folder": f, "Name": j.Name, "QueueID": "main"})
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	if len(a.state.RecentFolders) != 2 || a.state.RecentFolders[0] != two || a.state.RecentFolders[1] != one {
		t.Fatal(a.state.RecentFolders)
	}
	j := prepareTest(t, a, "c.zip")
	repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "cancel", "Folder": filepath.Join(t.TempDir(), "x")})
	if len(a.state.RecentFolders) != 2 {
		t.Fatal("cancel changed recent folders")
	}
	a2, e := newApp(a.dir)
	if e != nil || len(a2.state.RecentFolders) != 2 {
		t.Fatal("recent folders lost on restart")
	}
	w := repairRequest(t, a, "clear-recent-folders", map[string]interface{}{})
	if w.Code != 200 || len(a.state.RecentFolders) != 0 {
		t.Fatal("not cleared", w.Code)
	}
}
