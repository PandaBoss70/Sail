package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

func settingsToken(value interface{}) string {
	b, _ := json.Marshal(value)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Caller holds App.mu. Runtime progress is deliberately excluded so downloads do
// not invalidate edits, while another window's saved configuration does.
func (a *App) settingsTokens() map[string]string {
	out := map[string]string{"settings": settingsToken([]interface{}{a.state.Language, a.state.Folder, a.state.Limit, a.state.MaxConnections, a.state.HideProgressOnStart, a.state.HideCompletion, a.state.ConnectionRules})}
	out["download-quota"] = a.downloadQuotaToken()
	out["manual-url-history"] = settingsToken([]interface{}{a.state.ManualURLHistoryEnabled, a.state.ManualURLHistory})
	out["download-toolbar"] = settingsToken(a.downloadToolbar())
	out["virus-mode"] = settingsToken(a.state.VirusCheckMode)
	out["virus-key"] = settingsToken(a.state.VirusKeySet)
	out["clipboard-capture"] = settingsToken(a.state.ClipboardCapture)
	out["startup-set"] = a.startupToken()
	out["when-done"] = settingsToken(a.state.WhenDone)
	out["server-date"] = settingsToken(a.state.PreserveServerDate)
	out["manual-user-agent"] = settingsToken(a.state.ManualUserAgent)
	out["download-proxy"] = settingsToken(a.state.DownloadProxy)
	out["theme"] = settingsToken(a.state.Theme)
	out["list-appearance"] = settingsToken(a.listAppearance())
	out["temporary-storage"] = settingsToken(a.state.TemporaryFolder)
	out["categories"] = settingsToken([]interface{}{a.state.CategoriesEnabled, a.state.Categories})
	for _, j := range a.state.Jobs {
		out["dynamic-job:"+j.ID] = dynamicJobToken(j)
		out["job-category:"+j.ID] = settingsToken(j.CategoryID)
		out["job-properties:"+j.ID] = settingsToken([]string{j.Description, j.Referrer})
		out["job-speed-limit:"+j.ID] = settingsToken(j.SpeedLimitOverride)
		out["job-retry-policy:"+j.ID] = settingsToken([]interface{}{j.RetryPolicy, j.RetryOff})
	}
	for _, q := range a.state.Queues {
		out["managed-queue:"+q.ID] = settingsToken([]interface{}{q.Name, q.Folder, q.Concurrent})
		if q.Recurring == nil {
			out["recurring-queue:"+q.ID] = settingsToken(nil)
		} else {
			out["recurring-queue:"+q.ID] = settingsToken([]interface{}{q.Recurring.Enabled, q.Recurring.Schedule})
		}
	}
	return out
}
