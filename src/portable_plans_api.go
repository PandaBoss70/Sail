package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

// Local page only, behind common host/token/header guards. Not an upload or
// public share. Import is JSON data, never a filesystem path to read.
func (a *App) portablePlansAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+a.host {
		http.Error(w, "Download plans require the local Sail page", 403)
		return
	}
	var q struct {
		Action, Data, Token, QueueID, Folder, RequestID, ID string
		IDs                                                 []string
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
	if e != nil || !utf8.Valid(raw) || !strictPortableJSON(raw) || !portableJSONScalars(raw) {
		http.Error(w, "Invalid Sail download plans file", 400)
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		http.Error(w, "Invalid Sail download plans file", 400)
		return
	}
	var more interface{}
	if d.Decode(&more) != io.EOF {
		http.Error(w, "Invalid Sail download plans file", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	fail := func(e error) { http.Error(w, e.Error(), 400) }
	switch q.Action {
	case "export-review":
		v, token, e := a.reviewPortablePlanExport(q.IDs)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"Plans": v, "Token": token})
	case "export":
		raw, e := a.confirmPortablePlanExport(q.Token)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]string{"Data": string(raw)})
	case "import-review":
		v, token, e := a.reviewPortablePlanImportOffLock([]byte(q.Data), q.QueueID, q.Folder)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"Plans": v.Plans, "Token": token, "QueueID": q.QueueID, "Folder": q.Folder, "RequestID": a.portablePlanReview.RequestID})
	case "import":
		ids, e := a.applyPortablePlanImportOffLock([]byte(q.Data), q.QueueID, q.Folder, q.Token)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"IDs": ids})
	case "restart-review":
		a.portableRestartReview = portableRestartReview{}
		j, paths, e := a.snapshotThenInspect(func() *Job { return a.findPortableRestartMember(q.ID) })
		if e != nil {
			fail(e)
			return
		}
		names := make([]string, len(paths))
		for i, p := range paths {
			names[i] = p.Path
		}
		j, _, token, e := a.commitPortableRestartReview(j, names)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"Job": map[string]string{"URL": j.URL, "Name": j.Name, "Folder": j.Folder, "QueueID": j.QueueID, "Description": j.Description}, "Paths": paths, "Token": token, "RequestID": a.portableRestartReview.RequestID})
	case "restart":
		ids, e := a.applyPortableRestartOffLock(q.ID, q.Token)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"IDs": ids})
	case "retained-review":
		j, paths, e := a.snapshotThenInspect(func() *Job {
			for _, j := range a.state.Jobs {
				if j.ID == q.ID && j.PortableRetained {
					return j
				}
			}
			return nil
		})
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"Paths": paths, "Token": settingsToken([]interface{}{j, paths})})
	case "retained-discard-review":
		v, e := a.reviewPortableDiscard(q.ID)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, v)
	case "retained-discard":
		removed, e := a.applyPortableDiscard(q.ID, q.Token)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"Removed": removed})
	case "retained-forget":
		if e := a.forgetPortableRetainedOffLock(q.ID, q.Token); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "import-status":
		if len(q.RequestID) != 54 || !strings.HasPrefix(q.RequestID, "plans-") {
			http.Error(w, "Invalid Sail download plans file", 400)
			return
		}
		for _, r := range a.state.BatchReceipts {
			if r.RequestID == q.RequestID {
				present := 0
				for _, id := range r.IDs {
					if a.hasJob(id) {
						present++
					}
				}
				jsonOut(w, map[string]interface{}{"Found": true, "IDs": r.IDs, "Present": present, "Removed": len(r.IDs) - present})
				return
			}
		}
		jsonOut(w, map[string]interface{}{"Found": false})
	case "cancel":
		a.portableDiscardReview = portableDiscardReview{}
		a.portableRestartReview = portableRestartReview{}
		a.portablePlanReview = portablePlanReview{}
		a.portablePlanExportReview = portablePlanExportReview{}
		jsonOut(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "Invalid Sail download plans file", 400)
	}
}
