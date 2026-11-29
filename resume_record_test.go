package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func goodResumeRecord() ResumeAdoptionRecord {
	return ResumeAdoptionRecord{JobID: "j1", URL: "https://example.com/a.bin", Validator: `"abc"`, Total: 100, Bytes: 40, PrefixSHA: strings.Repeat("a", 64)}
}

func TestResumeRecordRoundTripAndExclusive(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rec.json")
	if e := writeResumeRecord(p, goodResumeRecord()); e != nil {
		t.Fatal(e)
	}
	got, e := readResumeRecord(p)
	if e != nil || got != goodResumeRecord() {
		t.Fatal(got, e)
	}
	// An existing file (even another owner's) is never overwritten.
	if e := writeResumeRecord(p, goodResumeRecord()); e == nil {
		t.Fatal("overwrote an existing file")
	}
	if e := writeResumeRecord(filepath.Join(t.TempDir(), "bad.json"), ResumeAdoptionRecord{}); e == nil {
		t.Fatal("wrote an unusable record")
	}
}

func TestResumeRecordRefusesUntrustworthyFiles(t *testing.T) {
	d := t.TempDir()
	for name, body := range map[string]string{
		"empty":    "",
		"junk":     "not json",
		"version":  `{"version":2,"JobID":"j","URL":"https://e/x","Validator":"\"a\"","Total":10,"Bytes":5,"PrefixSHA":"` + strings.Repeat("a", 64) + `"}`,
		"unknown":  `{"version":1,"JobID":"j","URL":"https://e/x","Validator":"\"a\"","Total":10,"Bytes":5,"PrefixSHA":"` + strings.Repeat("a", 64) + `","x":1}`,
		"weak":     `{"version":1,"JobID":"j","URL":"https://e/x","Validator":"W/\"a\"","Total":10,"Bytes":5,"PrefixSHA":"` + strings.Repeat("a", 64) + `"}`,
		"trailing": `{"version":1,"JobID":"j","URL":"https://e/x","Validator":"\"a\"","Total":10,"Bytes":5,"PrefixSHA":"` + strings.Repeat("a", 64) + `"} {}`,
		"huge":     strings.Repeat(" ", resumeRecordMaxBytes+10),
	} {
		p := filepath.Join(d, name)
		os.WriteFile(p, []byte(body), 0o600)
		if _, e := readResumeRecord(p); e == nil {
			t.Fatal("accepted", name)
		}
	}
	if _, e := readResumeRecord(d); e == nil {
		t.Fatal("accepted a directory")
	}
	if _, e := readResumeRecord(filepath.Join(d, "missing")); e == nil {
		t.Fatal("accepted a missing file")
	}
}

func TestResumeRecordRefusesDuplicateAndAliasedKeys(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rec.json")
	if e := writeResumeRecord(p, goodResumeRecord()); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	dup := filepath.Join(dir, "dup.json")
	os.WriteFile(dup, []byte(strings.Replace(s, "{", `{"version":1,`, 1)), 0o600)
	if _, e := readResumeRecord(dup); e == nil {
		t.Fatal("duplicate key accepted")
	}
	alias := filepath.Join(dir, "alias.json")
	os.WriteFile(alias, []byte(strings.Replace(s, `"version"`, `"VERSION"`, 1)), 0o600)
	if _, e := readResumeRecord(alias); e == nil {
		t.Fatal("case alias accepted")
	}
	if _, e := readResumeRecord(p); e != nil {
		t.Fatal(e)
	}
}
