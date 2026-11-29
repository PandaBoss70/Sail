package main

import "strings"

const manualURLHistoryLimit = 50

// History is an explicit local convenience, never a source of requests. It is
// independent of the existing job list and is empty unless opted in.
func normalizedManualURLHistory(values []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if len(raw) > 4096 || validateURL(raw) != nil || seen[raw] {
			continue
		}
		seen[raw] = true
		out = append(out, raw)
		if len(out) == manualURLHistoryLimit {
			break
		}
	}
	return out
}
func (a *App) rememberManualURL(j *Job) {
	if !a.state.ManualURLHistoryEnabled || j.RequestID != "" || j.Source != "Sail direct" || j.IsVideo {
		return
	}
	a.state.ManualURLHistory = normalizedManualURLHistory(append([]string{j.URL}, a.state.ManualURLHistory...))
}
func (a *App) saveManualURLHistory(enabled bool, clear bool) error {
	oldEnabled, oldValues := a.state.ManualURLHistoryEnabled, a.state.ManualURLHistory
	a.state.ManualURLHistoryEnabled = enabled
	if clear || !enabled {
		a.state.ManualURLHistory = []string{}
	}
	if e := a.save(); e != nil {
		a.state.ManualURLHistoryEnabled = oldEnabled
		a.state.ManualURLHistory = oldValues
		return e
	}
	return nil
}
