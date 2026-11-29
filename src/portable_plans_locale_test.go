package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestPortablePlansCatalogCoverage(t *testing.T) {
	keys := map[string]bool{}
	re := regexp.MustCompile(`(?:errors.New|http.Error\(w,)\("([^"\n]+)"`)
	// Go errors plus every quoted frontend presentation key.
	for _, path := range []string{"portable_plans.go", "portable_plans_admission.go", "portable_plans_export.go", "portable_plans_api.go", "portable_plans_restart.go"} {
		raw, _ := os.ReadFile(path)
		for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
			keys[m[1]] = true
		}
	}

	js, _ := os.ReadFile("portable_plans_ui.js")
	for _, pattern := range []string{`st\('([^'\n]+)'`, `(?:title|privacy|limits|network|defaults|review):'([^'\n]+)'`} {
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(string(js), -1) {
			keys[m[1]] = true
		}
	}

	// Explicit stable list, including diagnostics added to other modules.
	for _, key := range []string{"Imported plans do not support dynamic mode", "Imported plans do not support synchronization capture", "Imported plan partial path already exists; review destination", "Imported plan request headers need review", "Imported plan destination needs review", "Imported plan transfer failed; review source and public-network policy"} {
		keys[key] = true
	}
	paths, _ := filepath.Glob("locales/*.json")
	for _, p := range paths {
		raw, _ := os.ReadFile(p)
		var catalog map[string]string
		json.Unmarshal(raw, &catalog)
		for key := range keys {
			if catalog[key] == "" {
				t.Errorf("%s missing %s", p, key)
			}
		}
	}
}
