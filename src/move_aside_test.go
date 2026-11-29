package main

import (
	"os"
	"path/filepath"
	"testing"
)

func enableMoveAsideForTest(t *testing.T) {
	moveAsideExecuteSupported = true
	t.Cleanup(func() { moveAsideExecuteSupported = false })
}

func TestMoveExistingAsideRefusedWhileNotValidated(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	a.state.Jobs = []*Job{{ID: "m", URL: "https://example.test/a", Name: "a.bin", Status: "pending", Folder: folder}}
	os.WriteFile(filepath.Join(folder, "a.bin"), []byte("original"), 0600)
	_, to, id, e := a.moveExistingAside("m", folder, "a.bin", "", "", false)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", to, id, true); e == nil {
		t.Fatal("move executed while unsupported")
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "a.bin")); string(b) != "original" {
		t.Fatal("file touched")
	}
}

func TestMoveExistingAsideKeepsDataAndNeverReplaces(t *testing.T) {
	enableMoveAsideForTest(t)
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "m", URL: "https://example.test/a", Name: "a.bin", Status: "pending", Folder: folder}
	a.state.Jobs = []*Job{j}
	os.WriteFile(filepath.Join(folder, "a.bin"), []byte("original"), 0600)
	os.WriteFile(filepath.Join(folder, "a (earlier).bin"), []byte("older"), 0600)
	// preview changes nothing and names the free target
	from, to, id1, e := a.moveExistingAside("m", folder, "a.bin", "", "", false)
	if e != nil || from != "a.bin" || to != "a (earlier 2).bin" {
		t.Fatal(from, to, e)
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "a.bin")); string(b) != "original" {
		t.Fatal("preview moved the file")
	}
	// the confirmed names must match the current folder
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", "a (earlier 5).bin", id1, true); e == nil {
		t.Fatal("stale confirmation accepted")
	}
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", to, "", true); e == nil {
		t.Fatal("confirmation without file identity accepted")
	}
	// a different file swapped in under the same name after the preview is refused and left in place
	os.WriteFile(filepath.Join(folder, "a.bin"), []byte("swapped-in-longer"), 0600)
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", to, id1, true); e == nil {
		t.Fatal("swapped file accepted")
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "a.bin")); string(b) != "swapped-in-longer" {
		t.Fatal("refused move changed the file")
	}
	os.WriteFile(filepath.Join(folder, "a.bin"), []byte("original"), 0600)
	_, _, id1, _ = a.moveExistingAside("m", folder, "a.bin", "", "", false)
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", to, id1, true); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Lstat(filepath.Join(folder, "a.bin")); !os.IsNotExist(e) {
		t.Fatal("original name still taken")
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "a (earlier 2).bin")); string(b) != "original" {
		t.Fatal("data lost or changed")
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "a (earlier).bin")); string(b) != "older" {
		t.Fatal("an earlier copy was touched")
	}
}

func TestMoveExistingAsideRefusals(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "m", URL: "https://example.test/a", Name: "a.bin", Status: "pending", Folder: folder}
	other := &Job{ID: "o", URL: "https://example.test/b", Name: "b.bin", Status: "paused", Folder: folder}
	a.state.Jobs = []*Job{j, other}
	os.WriteFile(filepath.Join(folder, "b.bin"), []byte("busy"), 0600)
	os.WriteFile(filepath.Join(folder, "real"), []byte("x"), 0600)
	os.Symlink(filepath.Join(folder, "real"), filepath.Join(folder, "link.bin"))
	os.Mkdir(filepath.Join(folder, "dir.bin"), 0700)
	for _, n := range []string{"b.bin", "link.bin", "dir.bin", "missing.bin"} {
		if _, _, _, e := a.moveExistingAside("m", folder, n, "", "", false); e == nil {
			t.Fatal("accepted", n)
		}
	}
	if _, _, _, e := a.moveExistingAside("m", "relative", "a.bin", "", "", false); e == nil {
		t.Fatal("relative folder")
	}
	if _, _, _, e := a.moveExistingAside("o", folder, "b.bin", "", "", false); e == nil {
		t.Fatal("non-pending job")
	}
	if _, e := os.Lstat(filepath.Join(folder, "link.bin")); e != nil {
		t.Fatal("link was touched")
	}
	// through the route
	os.WriteFile(filepath.Join(folder, "a.bin"), []byte("original"), 0600)
	r := repairRequest(t, a, "move-existing-aside", map[string]interface{}{"ID": "m", "Folder": folder, "Name": "a.bin"})
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "a.bin")); string(b) != "original" {
		t.Fatal("route preview moved the file")
	}
}

func TestMoveExistingAsideBoundToJobAndFileIdentity(t *testing.T) {
	enableMoveAsideForTest(t)
	a := testApp(t)
	folder := t.TempDir()
	other := t.TempDir()
	j := &Job{ID: "m", URL: "https://example.test/a", Name: "a.bin", Status: "pending", Folder: folder}
	a.state.Jobs = []*Job{j}
	os.WriteFile(filepath.Join(folder, "a.bin"), []byte("original"), 0600)
	os.WriteFile(filepath.Join(other, "victim.docx"), []byte("v"), 0600)
	// an unrelated folder or name is refused in preview and execute, and nothing moves
	for _, c := range [][2]string{{other, "victim.docx"}, {other, "a.bin"}, {folder, "victim.docx"}} {
		if _, _, _, e := a.moveExistingAside("m", c[0], c[1], "", "", false); e == nil {
			t.Fatal("unrelated destination accepted", c)
		}
		if _, _, _, e := a.moveExistingAside("m", c[0], c[1], "victim (earlier).docx", "x", true); e == nil {
			t.Fatal("unrelated destination executed", c)
		}
	}
	if _, e := os.Lstat(filepath.Join(other, "victim.docx")); e != nil {
		t.Fatal("unrelated file touched")
	}
	_, to, id1, e := a.moveExistingAside("m", folder, "a.bin", "", "", false)
	if e != nil {
		t.Fatal(e)
	}
	// a different file with the same name, size and modification time is refused (file id differs)
	st, _ := os.Lstat(filepath.Join(folder, "a.bin"))
	os.WriteFile(filepath.Join(folder, "new.tmp"), []byte("original"), 0600)
	os.Chtimes(filepath.Join(folder, "new.tmp"), st.ModTime(), st.ModTime())
	os.Rename(filepath.Join(folder, "new.tmp"), filepath.Join(folder, "a.bin"))
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", to, id1, true); e == nil {
		t.Fatal("replaced file accepted")
	}
	if _, e := os.Lstat(filepath.Join(folder, to)); e == nil {
		t.Fatal("refused move created a file")
	}
	// a folder path that goes through a link is refused
	link := filepath.Join(t.TempDir(), "lnk")
	if os.Symlink(folder, link) == nil {
		j.Folder = link
		if _, _, _, e = a.moveExistingAside("m", link, "a.bin", "", "", false); e == nil {
			t.Fatal("link in folder path accepted")
		}
		j.Folder = folder
	}
	// a job that is no longer pending is refused at execute time
	_, to, id1, _ = a.moveExistingAside("m", folder, "a.bin", "", "", false)
	j.Status = "downloading"
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", to, id1, true); e == nil {
		t.Fatal("non-pending job accepted")
	}
	j.Status = "pending"
	if _, _, _, e = a.moveExistingAside("m", folder, "a.bin", to, id1, true); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(filepath.Join(folder, to)); string(b) != "original" {
		t.Fatal("data lost")
	}
}
