package main

import (
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
)

type DownloadCategory struct {
	RememberLastFolder bool
	ID                 string
	Name               string
	Extensions         []string
	Folder             string
	Sites              []string
}

func normalizeCategories(input []DownloadCategory) ([]DownloadCategory, error) {
	if len(input) > 100 {
		return nil, errors.New("Maximum 100 categories")
	}
	out := make([]DownloadCategory, 0, len(input))
	seen := map[string]bool{}
	names := map[string]bool{}
	for _, c := range input {
		c.ID = strings.TrimSpace(c.ID)
		c.Name = strings.TrimSpace(c.Name)
		c.Folder = strings.TrimSpace(c.Folder)
		if c.ID == "" || len(c.ID) > 80 || strings.ContainsAny(c.ID, "/\\ \t\r\n") || seen[c.ID] {
			return nil, errors.New("Invalid or duplicate category ID")
		}
		seen[c.ID] = true
		if c.Name == "" || len([]rune(c.Name)) > 80 || names[strings.ToLower(c.Name)] || strings.ContainsAny(c.Name, "\r\n") {
			return nil, errors.New("Enter a unique category name, up to 80 characters")
		}
		names[strings.ToLower(c.Name)] = true
		if c.Folder != "" && !filepath.IsAbs(c.Folder) {
			return nil, errors.New("Choose an absolute category folder or leave it empty")
		}
		if len(c.Extensions) > 100 || len(c.Sites) > 100 {
			return nil, errors.New("Maximum 100 extensions and sites per category")
		}
		exts := []string{}
		extSeen := map[string]bool{}
		for _, ext := range c.Extensions {
			ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
			if ext == "" || len(ext) > 20 {
				return nil, errors.New("Invalid category extension")
			}
			for _, r := range ext {
				if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
					return nil, errors.New("Use extensions without wildcards or paths")
				}
			}
			if !extSeen[ext] {
				exts = append(exts, ext)
				extSeen[ext] = true
			}
		}
		c.Extensions = exts
		rules := make([]ConnectionRule, 0, len(c.Sites))
		for _, s := range c.Sites {
			rules = append(rules, ConnectionRule{Host: s, Connections: 1})
		}
		norm, e := normalizeConnectionRules(rules)
		if e != nil {
			return nil, e
		}
		c.Sites = []string{}
		for _, r := range norm {
			c.Sites = append(c.Sites, r.Host)
		}
		for _, r := range c.Name {
			if unicode.IsControl(r) {
				return nil, errors.New("Invalid category name")
			}
		}
		out = append(out, c)
	}
	return out, nil
}
func (a *App) categoryByID(id string) *DownloadCategory {
	for i := range a.state.Categories {
		if a.state.Categories[i].ID == id {
			return &a.state.Categories[i]
		}
	}
	return nil
}

// Ordered first match. An empty extension list never captures unknown files.
// Sites restrict an extension match, they do not override the extension rule.
func (a *App) suggestedCategory(raw, name string) *DownloadCategory {
	if !a.state.CategoriesEnabled {
		return nil
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if ext == "" {
		return nil
	}
	u, e := url.Parse(raw)
	if e != nil {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for i := range a.state.Categories {
		c := &a.state.Categories[i]
		matched := false
		for _, v := range c.Extensions {
			if v == ext {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if len(c.Sites) == 0 {
			return c
		}
		for _, s := range c.Sites {
			if host == s || strings.HasPrefix(s, "*.") && strings.HasSuffix(host, s[1:]) {
				return c
			}
		}
	}
	return nil
}
func (a *App) suggestJobCategory(j *Job, changeFolder bool) {
	name := j.Name
	if j.IsVideo {
		if j.VideoOutputExt == "" {
			return
		}
		name = j.VideoName + "." + j.VideoOutputExt
	}
	if c := a.suggestedCategory(j.URL, name); c != nil {
		j.CategoryID = c.ID
		if changeFolder && c.Folder != "" && j.Dynamic == nil {
			j.Folder = c.Folder
		}
	}
}
func (a *App) saveCategories(input []DownloadCategory, enabled bool) error {
	normalized, e := normalizeCategories(input)
	if e != nil {
		return e
	}
	rollback := a.stateRollback()
	a.state.Categories = normalized
	a.state.CategoriesEnabled = enabled
	for _, j := range a.state.Jobs {
		if j.CategoryID != "" && a.categoryByID(j.CategoryID) == nil {
			j.CategoryID = ""
		}
	}
	if e = a.save(); e != nil {
		rollback()
		return e
	}
	return nil
}
