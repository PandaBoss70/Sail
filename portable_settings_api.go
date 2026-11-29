package main

import (
	"encoding/json"
	"io"
	"net/http"
)

// Called behind the shared host/token/header/origin checks.
func (a *App) portableSettingsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+a.host {
		http.Error(w, "Portable preferences require the local Sail page", 403)
		return
	}
	var q struct{ Action, Data, ReviewToken string }
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 100000))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		http.Error(w, "Invalid Sail portable settings file", 400)
		return
	}
	var extra interface{}
	if d.Decode(&extra) != io.EOF {
		http.Error(w, "Invalid Sail portable settings file", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	fail := func(e error) { http.Error(w, e.Error(), 400) }
	switch q.Action {
	case "export":
		v := a.portableSettingsSnapshot()
		if _, e := normalizedPortableSettings(v); e != nil {
			fail(e)
			return
		}
		raw, e := json.MarshalIndent(v, "", "  ")
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]string{"Data": string(raw)})
	case "preview":
		v, e := decodePortableSettings([]byte(q.Data))
		if e != nil {
			fail(e)
			return
		}
		token, _ := a.portableImportToken([]byte(q.Data))
		jsonOut(w, map[string]interface{}{"Before": a.portableSettingsSnapshot(), "After": v, "ReviewToken": token})
	case "apply":
		if e := a.applyReviewedPortableSettings([]byte(q.Data), q.ReviewToken); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "Choose portable settings export, preview or apply", 400)
	}
}
