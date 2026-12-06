package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every string the Download rules screen shows is a key of every locale, so no rule text appears untranslated.
func TestSmartRulesUIStringsAreTranslated(t *testing.T) {
	js, e := os.ReadFile("smart_rules_ui.js")
	if e != nil {
		t.Fatal(e)
	}
	keys := map[string]bool{}
	for _, m := range regexp.MustCompile(`st\('((?:[^'\\]|\\.)*)'`).FindAllStringSubmatch(string(js), -1) {
		if k := strings.ReplaceAll(m[1], `\'`, "'"); strings.Contains(k, " ") {
			keys[k] = true
		}
	}
	if len(keys) < 20 {
		t.Fatal("too few strings found", len(keys))
	}
	for _, dir := range []string{"locales", "extension/locales"} {
		for _, loc := range []string{"ar", "de", "es", "es-419", "fr", "hi", "la", "pt", "ru", "zh-CN"} {
			b, _ := os.ReadFile(dir + "/" + loc + ".json")
			m := map[string]string{}
			if json.Unmarshal(b, &m) != nil {
				t.Fatal("bad json", dir, loc)
			}
			for k := range keys {
				if m[k] == "" || m[k] == k {
					t.Errorf("%s/%s: %q not translated", dir, loc, k)
				}
			}
		}
	}
}

// Every error the rules backend can return has a translation.
func TestSmartRulesErrorsAreTranslated(t *testing.T) {
	src, _ := os.ReadFile("smart_rules.go")
	for _, m := range regexp.MustCompile(`errors\.New\("([^"]+)"\)`).FindAllStringSubmatch(string(src), -1) {
		for _, loc := range []string{"ar", "de", "es", "fr", "hi", "la", "pt", "ru", "zh-CN"} {
			b, _ := os.ReadFile("locales/" + loc + ".json")
			mm := map[string]string{}
			json.Unmarshal(b, &mm)
			if mm[m[1]] == "" || mm[m[1]] == m[1] {
				t.Errorf("%s: %q not translated", loc, m[1])
			}
		}
	}
}
