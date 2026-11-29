package main

import "errors"

type DownloadColumn struct {
	Key     string
	Visible bool
	Width   int
}
type DownloadListAppearance struct {
	Columns    []DownloadColumn
	FontSize   int
	FontFamily string
}

func defaultListAppearance() DownloadListAppearance {
	return DownloadListAppearance{FontSize: 13, Columns: []DownloadColumn{{"Filename", true, 210}, {"File size", true, 110}, {"Status", true, 130}, {"Download progress", true, 175}, {"Transfer speed", true, 140}, {"Time left", true, 120}, {"Queue", true, 150}}}
}
func normalizeListAppearance(p DownloadListAppearance) (DownloadListAppearance, error) {
	defaults := defaultListAppearance()
	switch p.FontFamily {
	case "", "system", "serif", "monospace":
	default:
		return p, errors.New("Choose a supported list font family")
	}
	if p.FontSize < 11 || p.FontSize > 22 {
		return p, errors.New("Choose a list font size from 11 to 22")
	}
	if len(p.Columns) != len(defaults.Columns) {
		return p, errors.New("Download columns must include each supported column once")
	}
	valid := map[string]bool{}
	for _, c := range defaults.Columns {
		valid[c.Key] = true
	}
	seen := map[string]bool{}
	for i, c := range p.Columns {
		if !valid[c.Key] || seen[c.Key] || c.Width < 80 || c.Width > 600 {
			return p, errors.New("Each download column needs a unique name and width from 80 to 600")
		}
		if c.Key == "Filename" {
			p.Columns[i].Visible = true
		}
		seen[c.Key] = true
	}
	return p, nil
}
func (a *App) listAppearance() DownloadListAppearance {
	if a.state.ListAppearance == nil {
		return defaultListAppearance()
	}
	return *a.state.ListAppearance
}
func (a *App) saveListAppearance(p DownloadListAppearance) error {
	n, e := normalizeListAppearance(p)
	if e != nil {
		return e
	}
	old := a.state.ListAppearance
	a.state.ListAppearance = &n
	if e = a.save(); e != nil {
		a.state.ListAppearance = old
		return e
	}
	return nil
}
