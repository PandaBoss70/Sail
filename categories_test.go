package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCategoryRulesAndDestinations(t *testing.T) {
	a := testApp(t)
	folder := filepath.Join(t.TempDir(), "docs")
	cats := []DownloadCategory{{ID: "site", Name: "Site docs", Extensions: []string{".PDF"}, Folder: folder, Sites: []string{"*.Example.com."}}, {ID: "docs", Name: "Documents", Extensions: []string{"pdf"}}}
	if e := a.saveCategories(cats, true); e != nil {
		t.Fatal(e)
	}
	for _, v := range []struct{ u, n, w string }{{"https://a.example.com/a.PDF", "a.PDF", "site"}, {"https://example.com/a.pdf", "a.pdf", "docs"}, {"https://example.com.evil.test/a.pdf", "a.pdf", "docs"}, {"https://other.test/a.pdf", "a.pdf", "docs"}, {"https://other.test/a.pdf", "a.exe", ""}} {
		c := a.suggestedCategory(v.u, v.n)
		id := ""
		if c != nil {
			id = c.ID
		}
		if id != v.w {
			t.Fatal(v, id)
		}
	}
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://a.example.com/a.pdf", "Name": "a.pdf"})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	if j.CategoryID != "site" || j.Folder != folder {
		t.Fatal(j)
	}
	explicit := filepath.Join(t.TempDir(), "explicit")
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Folder": explicit, "Name": "renamed.pdf", "CategoryID": "docs", "QueueID": "main"})
	if w.Code != 200 || j.Folder != explicit || j.CategoryID != "docs" {
		t.Fatal(w.Body.String(), j)
	}
	if _, e := os.Stat(folder); !os.IsNotExist(e) {
		t.Fatal("rule application created destination", e)
	}
	beforeFolder := a.state.Folder
	w = repairRequest(t, a, "job-category", map[string]interface{}{"ID": j.ID, "CategoryID": "site"})
	if w.Code != 200 || j.Folder != explicit || a.state.Folder != beforeFolder {
		t.Fatal("label changed destination")
	}
	if e := a.saveCategories(nil, false); e != nil || j.CategoryID != "" || j.Folder != explicit {
		t.Fatal("deletion moved job", e)
	}
	b, e := newApp(a.dir)
	if e != nil || b.state.Jobs[0].Folder != explicit || len(b.state.Categories) != 0 {
		t.Fatal("not persisted", e)
	}
}
func TestCategoriesAtomicConflictAndBatch(t *testing.T) {
	a := testApp(t)
	token := a.settingsTokens()["categories"]
	input := []DownloadCategory{{ID: "a", Name: "PDF", Extensions: []string{"pdf"}, Folder: t.TempDir()}}
	if e := a.saveCategories(input, true); e != nil {
		t.Fatal(e)
	}
	w := repairRequest(t, a, "categories", map[string]interface{}{"ExpectedSettingsToken": token, "Categories": []DownloadCategory{}, "CategoriesEnabled": false})
	if w.Code != 409 || !a.state.CategoriesEnabled {
		t.Fatal("stale overwrite", w.Code)
	}
	if e := a.saveCategories([]DownloadCategory{{ID: "bad", Name: "bad", Folder: "relative"}}, true); e == nil || a.state.Categories[0].ID != "a" {
		t.Fatal("invalid leaked")
	}
	explicit := t.TempDir()
	ids, e := a.admitBatch([]BatchAdmissionEntry{{URL: "https://example.test/a.pdf", Name: "a.pdf"}}, "main", explicit, "cat-batch")
	if e != nil {
		t.Fatal(e)
	}
	j := a.state.Jobs[len(a.state.Jobs)-1]
	if len(ids) != 1 || j.CategoryID != "a" || j.Folder != explicit {
		t.Fatal("batch rule overrode explicit destination", j)
	}
	old := a.state.Categories
	a.dir = filepath.Join(t.TempDir(), "absent")
	if e = a.saveCategories(nil, false); e == nil || len(a.state.Categories) != len(old) || j.CategoryID != "a" {
		t.Fatal("failed save leaked", e)
	}
}
func TestCategoryInvalidRules(t *testing.T) {
	for _, c := range []DownloadCategory{{ID: "x", Name: "X", Extensions: []string{"*"}}, {ID: "x", Name: "X", Sites: []string{"https://example.com"}}, {ID: "x", Name: "X", Sites: []string{"*.com:80"}}, {ID: "x", Name: "X", Extensions: []string{"../pdf"}}} {
		if _, e := normalizeCategories([]DownloadCategory{c}); e == nil {
			t.Fatal(c)
		}
	}
}
func TestCategoryVideoOutputAndEmptyDecisionFolder(t *testing.T) {
	a := testApp(t)
	folder := filepath.Join(t.TempDir(), "mkv")
	a.saveCategories([]DownloadCategory{{ID: "mp4", Name: "MP4", Extensions: []string{"mp4"}}, {ID: "mkv", Name: "MKV", Extensions: []string{"mkv"}, Folder: folder}, {ID: "mp3", Name: "MP3", Extensions: []string{"mp3"}}}, true)
	for _, ext := range []string{"mp3", "mkv", "mp4", "webm", ""} {
		j := &Job{URL: "https://example.test/watch", Name: "qualitylabel", IsVideo: true, VideoName: "title", VideoOutputExt: ext}
		a.suggestJobCategory(j, true)
		want := ext
		if ext == "webm" {
			want = ""
		}
		if j.CategoryID != want {
			t.Fatal(ext, j.CategoryID)
		}
	}
	j := prepareTest(t, a, "plain.bin")
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "plain.bin", "CategoryID": "mkv", "QueueID": "main"})
	if w.Code != 200 || j.Folder != folder || j.CategoryID != "mkv" {
		t.Fatal(w.Body.String(), j)
	}
}
func TestCategoryRememberFolderOptInAndRollback(t *testing.T) {
	a := testApp(t)
	old := t.TempDir()
	chosen := t.TempDir()
	a.saveCategories([]DownloadCategory{{ID: "docs", Name: "Docs", Extensions: []string{"pdf"}, Folder: old, RememberLastFolder: true}}, true)
	j := prepareTest(t, a, "a.pdf")
	global := a.state.Folder
	queue := a.queueByID("main").Folder
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "a.pdf", "Folder": chosen, "CategoryID": "docs", "QueueID": "main"})
	if w.Code != 200 || a.categoryByID("docs").Folder != chosen || a.state.Folder != global || a.queueByID("main").Folder != queue {
		t.Fatal(w.Body.String())
	}
	j2 := prepareTest(t, a, "b.pdf")
	if j2.Folder != chosen {
		t.Fatal("not remembered")
	}
	a.dir = filepath.Join(t.TempDir(), "absent")
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j2.ID, "Action": "queue", "Name": "b.pdf", "Folder": old, "CategoryID": "docs", "QueueID": "main"})
	if w.Code == 200 || a.categoryByID("docs").Folder != chosen || j2.Status != "pending" {
		t.Fatal("failed save leaked")
	}
}
func TestCategoryRememberDoesNotPinEmptyFallback(t *testing.T) {
	a := testApp(t)
	a.saveCategories([]DownloadCategory{{ID: "docs", Name: "Docs", Extensions: []string{"pdf"}, RememberLastFolder: true}}, true)
	j := prepareTest(t, a, "a.pdf")
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "a.pdf", "CategoryID": "docs", "QueueID": "main"})
	if w.Code != 200 || a.categoryByID("docs").Folder != "" {
		t.Fatal("implicit fallback pinned", w.Body.String())
	}
}
