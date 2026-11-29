package main

import "errors"

type ToolbarButton struct {
	Key     string
	Visible bool
}
type DownloadToolbar struct {
	Buttons []ToolbarButton
	Size    string
}

func defaultDownloadToolbar() DownloadToolbar {
	return DownloadToolbar{Size: "normal", Buttons: []ToolbarButton{{"startQueue", true}, {"pauseQueue", true}, {"retryFailed", true}, {"clearCompleted", true}, {"clearAll", true}, {"compact", true}}}
}
func normalizeDownloadToolbar(p DownloadToolbar) (DownloadToolbar, error) {
	if p.Size != "normal" && p.Size != "compact" {
		return p, errors.New("Choose a normal or compact toolbar")
	}
	if len(p.Buttons) != len(defaultDownloadToolbar().Buttons) {
		return p, errors.New("Toolbar must include each supported action once")
	}
	valid := map[string]bool{}
	for _, b := range defaultDownloadToolbar().Buttons {
		valid[b.Key] = true
	}
	seen := map[string]bool{}
	for _, b := range p.Buttons {
		if !valid[b.Key] || seen[b.Key] {
			return p, errors.New("Toolbar must include each supported action once")
		}
		seen[b.Key] = true
	}
	return p, nil
}
func (a *App) downloadToolbar() DownloadToolbar {
	if a.state.DownloadToolbar == nil {
		return defaultDownloadToolbar()
	}
	return *a.state.DownloadToolbar
}
func (a *App) saveDownloadToolbar(p DownloadToolbar) error {
	n, e := normalizeDownloadToolbar(p)
	if e != nil {
		return e
	}
	old := a.state.DownloadToolbar
	a.state.DownloadToolbar = &n
	if e = a.save(); e != nil {
		a.state.DownloadToolbar = old
		return e
	}
	return nil
}
