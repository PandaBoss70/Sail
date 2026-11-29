package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilenameSuggestionBoundariesAndNoMutation(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "suggest", Name: "archive.tar.gz", Status: "pending", Folder: folder}
	a.state.Jobs = []*Job{j, {ID: "other", Name: "archive (1).tar.gz", Status: "paused", Folder: folder}, {ID: "canceled", Name: "archive (2).tar.gz", Status: "canceled", Folder: folder}}
	os.WriteFile(filepath.Join(folder, "ARCHIVE.TAR.GZ"), []byte("original"), 0600)
	before, _ := json.Marshal(a.state)
	name, e := a.suggestUnusedFilename(j.ID, folder, j.Name)
	if e != nil || name != "archive (2).tar.gz" {
		t.Fatal(name, e)
	}
	after, _ := json.Marshal(a.state)
	if string(before) != string(after) {
		t.Fatal("suggestion mutated state")
	}
	for _, id := range []string{"bad", "other"} {
		if _, e := a.suggestUnusedFilename(id, folder, j.Name); e == nil {
			t.Fatal(id)
		}
	}
	j.IsVideo = true
	if _, e := a.suggestUnusedFilename(j.ID, folder, j.Name); e == nil {
		t.Fatal("video")
	}
	j.IsVideo = false
	if _, e := a.suggestUnusedFilename(j.ID, "relative", j.Name); e == nil {
		t.Fatal("relative")
	}
	block := filepath.Join(folder, "file")
	os.WriteFile(block, []byte("file"), 0600)
	if _, e := a.suggestUnusedFilename(j.ID, block, j.Name); e == nil {
		t.Fatal("nondir")
	}
	long := strings.Repeat("文", 116) + ".zip"
	a.state.Jobs = append(a.state.Jobs, &Job{ID: "long", Name: long, Folder: folder})
	name, e = a.suggestUnusedFilename(j.ID, folder, long)
	if e != nil || len([]rune(name)) > 120 || !strings.HasSuffix(name, " (1).zip") {
		t.Fatal(name, e)
	}
}
func TestFilenameSuggestionRouteRechecksFinalCollision(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "suggest", URL: "https://example.test/a", Name: "a.bin", Status: "pending", Folder: folder}
	a.state.Jobs = []*Job{j}
	os.WriteFile(filepath.Join(folder, "a.bin"), []byte("original"), 0600)
	response := repairRequest(t, a, "suggest-filename", map[string]interface{}{"ID": j.ID, "Folder": folder, "Name": j.Name})
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var result struct{ Name string }
	json.Unmarshal(response.Body.Bytes(), &result)
	if result.Name != "a (1).bin" || j.Name != "a.bin" || j.Status != "pending" {
		t.Fatal(result, j)
	}
	os.WriteFile(filepath.Join(folder, result.Name), []byte("raced"), 0600)
	response = repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Name": result.Name, "Folder": folder, "QueueID": "main", "Action": "queue"})
	if response.Code != 400 || j.Status != "pending" {
		t.Fatal("raced collision accepted", response.Code, j.Status)
	}
	data, _ := os.ReadFile(filepath.Join(folder, result.Name))
	if string(data) != "raced" {
		t.Fatal("overwritten")
	}
	os.Remove(filepath.Join(folder, result.Name))
	response = repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Name": result.Name, "Folder": folder, "QueueID": "main", "Action": "queue"})
	if response.Code != 200 || j.Name != result.Name || j.Status != "queued" {
		t.Fatal(response.Code, j.Status)
	}
	response = repairRequest(t, a, "suggest-filename", map[string]interface{}{"ID": strings.Repeat("x", 17000)})
	if response.Code != 400 {
		t.Fatal(response.Code)
	}
}

func TestFilenameSuggestionPreservesOverlongSuffix(t *testing.T) {
	for _, ext := range []string{".zip", ".tar.gz"} {
		got := suggestionSafeName(strings.Repeat("文", 130) + ext)
		if len([]rune(got)) > 120 || !strings.HasSuffix(got, ext) {
			t.Fatal(got)
		}
	}
}

func TestFilenameSuggestionEmptyStemUsesOriginalSanitizer(t *testing.T) {
	for _, name := range []string{".bashrc", ".tar.gz", ".zip", ""} {
		if got := suggestionSafeName(name); got != safeName(name) {
			t.Fatal(name, got, safeName(name))
		}
	}
}
