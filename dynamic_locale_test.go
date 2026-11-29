package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDynamicDiagnosticCatalogCoverage(t *testing.T) {
	paths, err := filepath.Glob("dynamic*.go")
	if err != nil {
		t.Fatal(err)
	}
	quotaPaths, e := filepath.Glob("download_quota*.go")
	if e != nil {
		t.Fatal(e)
	}
	paths = append(paths, quotaPaths...)
	keys := map[string]bool{}
	pattern := regexp.MustCompile(`(?:errors.New|fmt.Errorf)\("([^"\n]+)"`)
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		body, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		for _, match := range pattern.FindAllStringSubmatch(string(body), -1) {
			keys[match[1]] = true
		}
	}
	files, e := filepath.Glob("locales/*.json")
	if e != nil {
		t.Fatal(e)
	}
	placeholders := regexp.MustCompile(`%[sdwvq]|\{v\d+\}`)
	for _, path := range files {
		body, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		var catalog map[string]string
		if e = json.Unmarshal(body, &catalog); e != nil {
			t.Fatal(e)
		}
		other, e := os.ReadFile(filepath.Join("extension", path))
		if e != nil || string(other) != string(body) {
			t.Fatalf("catalog copies differ: %s", path)
		}
		for key := range keys {
			value, ok := catalog[key]
			if !ok || value == "" {
				t.Errorf("%s missing diagnostic %s", path, key)
				continue
			}
			if strings.Join(placeholders.FindAllString(key, -1), ",") != strings.Join(placeholders.FindAllString(value, -1), ",") {
				t.Errorf("%s placeholders differ: %s", path, key)
			}
		}
	}
}
