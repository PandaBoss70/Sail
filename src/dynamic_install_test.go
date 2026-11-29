package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestDynamicNoReplaceMoveAndCollision(t *testing.T) {
	dir := t.TempDir()
	source, target := filepath.Join(dir, "source"), filepath.Join(dir, "final")
	os.WriteFile(source, []byte("payload"), 0600)
	if e := moveDynamicNoReplace(source, target); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "payload" {
		t.Fatal(got)
	}
	os.WriteFile(source, []byte("different"), 0600)
	if e := moveDynamicNoReplace(source, target); e == nil {
		t.Fatal("overwritten")
	}
	got, _ = os.ReadFile(target)
	if string(got) != "payload" {
		t.Fatal("target changed")
	}
	got, _ = os.ReadFile(source)
	if string(got) != "different" {
		t.Fatal("source lost")
	}
}
func TestDynamicNoReplaceConcurrentInstall(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "final")
	var wg sync.WaitGroup
	results := make(chan []byte, 8)
	for i := 0; i < 8; i++ {
		payload := bytes.Repeat([]byte{byte(i + 1)}, 1000)
		source := filepath.Join(dir, string(rune('a'+i)))
		os.WriteFile(source, payload, 0600)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := installDynamicNoReplace(source, target); e == nil {
				results <- payload
			}
		}()
	}
	wg.Wait()
	close(results)
	count := 0
	for payload := range results {
		count++
		got, _ := os.ReadFile(target)
		if !bytes.Equal(got, payload) {
			t.Fatal("winner changed")
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}
