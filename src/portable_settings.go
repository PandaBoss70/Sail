package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

// Explicit portable allowlist. Never serialize State: it includes license,
// private URLs, paths, quota epochs and owned transfer references.
// This isolated codec is not wired to any route or UI yet.
type portableSailPreferences struct {
	Language            string
	Theme               string
	MaxConnections      int
	Limit               int64
	HideProgressOnStart bool
	HideCompletion      bool
	CompactReview       bool
	SkipStartDialog     bool
	PreserveServerDate  bool
	ManualUserAgent     string
	Toolbar             DownloadToolbar
	Appearance          DownloadListAppearance
}
type portableSailSettings struct {
	Format      string
	Version     int
	Preferences portableSailPreferences
}

func normalizedPortableSettings(v portableSailSettings) (portableSailSettings, error) {
	bad := errors.New("Invalid Sail portable settings file")
	if v.Format != "Sail portable settings" || v.Version != 1 {
		return v, bad
	}
	p := &v.Preferences
	if !validLanguage(p.Language) || p.Theme != "dark" && p.Theme != "light" && p.Theme != "system" || p.MaxConnections < 1 || p.MaxConnections > 32 || p.Limit < 0 || p.Limit > 1024*1024*1024 {
		return v, bad
	}
	var e error
	p.ManualUserAgent, e = normalizeManualUserAgent(p.ManualUserAgent)
	if e != nil {
		return v, bad
	}
	p.Toolbar, e = normalizeDownloadToolbar(p.Toolbar)
	if e != nil {
		return v, bad
	}
	p.Appearance, e = normalizeListAppearance(p.Appearance)
	if e != nil {
		return v, bad
	}
	return v, nil
}
func decodePortableSettings(data []byte) (portableSailSettings, error) {
	var v portableSailSettings
	bad := errors.New("Invalid Sail portable settings file")
	if len(data) > 65536 || !utf8.Valid(data) || !strictPortableJSON(data) {
		return v, bad
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil {
		return v, bad
	}
	var extra interface{}
	if d.Decode(&extra) != io.EOF {
		return v, bad
	}
	canonical, _ := json.Marshal(v)
	var actual, shape interface{}
	if json.Unmarshal(data, &actual) != nil || json.Unmarshal(canonical, &shape) != nil || !portableJSONShape(actual, shape) {
		return v, bad
	}
	return normalizedPortableSettings(v)
}

// Caller holds App.mu. Copy slices before allowing preview or normalization.
func (a *App) portableSettingsSnapshot() portableSailSettings {
	theme := a.state.Theme
	if theme != "dark" && theme != "light" && theme != "system" {
		theme = "dark"
	}
	language := a.state.Language
	if !validLanguage(language) {
		language = "en"
	}
	toolbar := a.downloadToolbar()
	if _, e := normalizeDownloadToolbar(toolbar); e != nil {
		toolbar = defaultDownloadToolbar()
	}
	toolbar.Buttons = append([]ToolbarButton(nil), toolbar.Buttons...)
	appearance := a.listAppearance()
	appearance.Columns = append([]DownloadColumn(nil), appearance.Columns...)
	if normalized, e := normalizeListAppearance(appearance); e != nil {
		appearance = defaultListAppearance()
	} else {
		appearance = normalized
	}
	connections := a.state.MaxConnections
	if connections < 1 {
		connections = 4
	}
	if connections > 32 {
		connections = 32
	}
	limit := a.state.Limit
	if limit < 0 {
		limit = 0
	}
	if limit > 1024*1024*1024 {
		limit = 1024 * 1024 * 1024
	}
	ua, e := normalizeManualUserAgent(a.state.ManualUserAgent)
	if e != nil {
		ua = ""
	}
	return portableSailSettings{Format: "Sail portable settings", Version: 1, Preferences: portableSailPreferences{Language: language, Theme: theme, MaxConnections: connections, Limit: limit, HideProgressOnStart: a.state.HideProgressOnStart, HideCompletion: a.state.HideCompletion, CompactReview: a.state.CompactReview, SkipStartDialog: a.state.SkipStartDialog, PreserveServerDate: a.state.PreserveServerDate, ManualUserAgent: ua, Toolbar: toolbar, Appearance: appearance}}
}

// Duplicate keys, case aliases and null/missing fields are refused, not merged.
func strictPortableJSON(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	var walk func(int) bool
	walk = func(depth int) bool {
		if depth > 16 {
			return false
		}
		v, e := d.Token()
		if e != nil {
			return false
		}
		if delim, ok := v.(json.Delim); ok {
			switch delim {
			case '{':
				seen := map[string]bool{}
				for d.More() {
					k, e := d.Token()
					name, ok := k.(string)
					fold := strings.ToLower(name)
					if e != nil || !ok || seen[fold] {
						return false
					}
					seen[fold] = true
					if !walk(depth + 1) {
						return false
					}
				}
				v, e = d.Token()
				return e == nil && v == json.Delim('}')
			case '[':
				for d.More() {
					if !walk(depth + 1) {
						return false
					}
				}
				v, e = d.Token()
				return e == nil && v == json.Delim(']')
			default:
				return false
			}
		}
		return v != nil
	}
	if !walk(0) {
		return false
	}
	_, e := d.Token()
	return e == io.EOF
}
func portableJSONShape(a, b interface{}) bool {
	switch x := a.(type) {
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !portableJSONShape(v, w) {
				return false
			}
		}
		return true
	case []interface{}:
		y, ok := b.([]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !portableJSONShape(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a != nil && b != nil && reflect.TypeOf(a) == reflect.TypeOf(b)
	}
}

// No route calls this yet. Import changes only reviewed portable preferences.
// Existing jobs, queues, paths, private/account state and quota remain untouched.
func (a *App) applyPortableSettings(data []byte, expected string) error {
	v, e := decodePortableSettings(data)
	if e != nil {
		return e
	}
	if expected == "" || expected != settingsToken(a.portableSettingsSnapshot()) {
		return errors.New("Portable settings changed; review the import again")
	}
	if reflect.DeepEqual(v, a.portableSettingsSnapshot()) {
		return nil
	}
	for _, j := range a.state.Jobs {
		if j.Running {
			return errors.New("Pause all transfers before importing portable settings")
		}
	}
	if a.quotaExternalOperations > 0 {
		return errors.New("Wait for video requests before importing portable settings")
	}
	p := v.Preferences
	old := a.state
	a.state.Language = p.Language
	a.state.Theme = p.Theme
	a.state.MaxConnections = p.MaxConnections
	a.state.Limit = p.Limit
	a.state.HideProgressOnStart = p.HideProgressOnStart
	a.state.HideCompletion = p.HideCompletion
	a.state.CompactReview = p.CompactReview
	a.state.SkipStartDialog = p.SkipStartDialog
	a.state.PreserveServerDate = p.PreserveServerDate
	a.state.ManualUserAgent = p.ManualUserAgent
	a.state.DownloadToolbar = &p.Toolbar
	a.state.ListAppearance = &p.Appearance
	if e = a.save(); e != nil {
		a.state = old
		return errors.New("Portable settings could not be saved; existing settings were kept")
	}
	return nil
}

func (a *App) portableImportToken(data []byte) (string, error) {
	v, e := decodePortableSettings(data)
	if e != nil {
		return "", e
	}
	return settingsToken([]interface{}{a.portableSettingsSnapshot(), v}), nil
}
func (a *App) applyReviewedPortableSettings(data []byte, review string) error {
	token, e := a.portableImportToken(data)
	if e != nil {
		return e
	}
	if review == "" || review != token {
		return errors.New("Portable settings changed; review the import again")
	}
	for _, j := range a.state.Jobs {
		if j.Running {
			return errors.New("Pause all transfers before importing portable settings")
		}
	}
	if a.quotaExternalOperations > 0 {
		return errors.New("Wait for video requests before importing portable settings")
	}
	return a.applyPortableSettings(data, settingsToken(a.portableSettingsSnapshot()))
}
