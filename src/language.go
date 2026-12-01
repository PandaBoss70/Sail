package main

import (
	"embed"
	"encoding/json"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed locales/*.json
var localeFiles embed.FS

func validLanguage(s string) bool {
	switch s {
	case "ar", "en", "zh-CN", "es", "fr", "pt", "hi", "ru", "la", "es-419", "de":
		return true
	}
	return false
}
func serveLocale(w http.ResponseWriter, r *http.Request, route string) bool {
	if r.Method != "GET" || !strings.HasPrefix(route, "locales/") {
		return false
	}
	name := strings.TrimSuffix(strings.TrimPrefix(route, "locales/"), ".json")
	if !validLanguage(name) {
		http.NotFound(w, r)
		return true
	}
	b, e := localeFiles.ReadFile("locales/" + name + ".json")
	if e != nil {
		http.Error(w, "Language catalog unavailable", 503)
		return true
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(b)
	return true
}

func savedLanguage(dir string) string {
	b, e := os.ReadFile(filepath.Join(dir, "state.json"))
	if e != nil {
		return "en"
	}
	var s struct{ Language string }
	if json.Unmarshal(b, &s) != nil || !validLanguage(s.Language) {
		return "en"
	}
	return s.Language
}
func nativeText(dir, key string) string {
	b, e := localeFiles.ReadFile("locales/" + savedLanguage(dir) + ".json")
	if e != nil {
		return key
	}
	var d map[string]string
	if json.Unmarshal(b, &d) != nil {
		return key
	}
	if d[key] != "" {
		return d[key]
	}
	return key
}

var localizedNode = regexp.MustCompile(`(data-i18n="([^"]*)"[^>]*>)([^<]*)`)

func localizedHelp(source []byte, code string) []byte {
	b, e := localeFiles.ReadFile("locales/" + code + ".json")
	if e != nil {
		return source
	}
	var d map[string]string
	if json.Unmarshal(b, &d) != nil {
		return source
	}
	output := localizedNode.ReplaceAllStringFunc(string(source), func(part string) string {
		m := localizedNode.FindStringSubmatch(part)
		key := html.UnescapeString(m[2])
		if v, ok := d[key]; ok {
			return m[1] + html.EscapeString(v)
		}
		return part
	})
	direction := "ltr"
	if code == "ar" {
		direction = "rtl"
	}
	output = strings.Replace(output, `<html lang="en">`, `<html lang="`+code+`" dir="`+direction+`">`, 1)
	output = strings.ReplaceAll(output, `<script src="locale.js"></script>`, "")
	return []byte(output)
}

func (a *App) nextDownloadFolder() string {
	if filepath.IsAbs(a.state.LastDownloadFolder) {
		return a.state.LastDownloadFolder
	}
	return a.state.Folder
}
