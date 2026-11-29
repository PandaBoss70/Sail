package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Caller holds App.mu. Validate everything before changing shared settings.
func (a *App) applySettings(folder string, limit int64, connections int, hideProgress, hideCompletion *bool, rules ...[]ConnectionRule) error {
	var normalized []ConnectionRule
	var e error
	if len(rules) > 0 && rules[0] != nil {
		normalized, e = normalizeConnectionRules(rules[0])
		if e != nil {
			return e
		}
	}
	if limit < 0 || limit > 1024*1024*1024 {
		return errors.New("invalid speed limit")
	}
	folder = strings.TrimSpace(folder)
	if folder == "" || !filepath.IsAbs(folder) {
		return errors.New("enter an absolute folder path")
	}
	if connections != 0 && (connections < 1 || connections > 32) {
		return errors.New("Connections must be between 1 and 32")
	}
	if a.folderInsideCredentials(folder) {
		return errors.New("Choose a folder outside Sail's private saved-logins folder")
	}
	if folder != a.state.Folder {
		if e := os.MkdirAll(folder, 0700); e != nil {
			return e
		}
	}
	old := a.state
	if len(rules) > 0 && rules[0] != nil {
		a.state.ConnectionRules = normalized
	}
	var q *DownloadQueue
	oldQueueFolder := ""
	if folder != a.state.Folder {
		q = a.queueByID("main")
		if q != nil {
			oldQueueFolder = q.Folder
			q.Folder = folder
		}
		a.state.Folder = folder
	}
	a.state.Limit = limit
	if connections != 0 {
		a.state.MaxConnections = connections
	}
	if hideProgress != nil {
		a.state.HideProgressOnStart = *hideProgress
	}
	if hideCompletion != nil {
		a.state.HideCompletion = *hideCompletion
	}
	if e := a.save(); e != nil {
		a.state = old
		if q != nil {
			q.Folder = oldQueueFolder
		}
		return e
	}
	return nil
}

// Language and other settings commit in the same state write.
func (a *App) applySettingsWithLanguage(language, folder string, limit int64, connections int, hp, hc *bool, rules []ConnectionRule) error {
	if language == "" {
		language = a.state.Language
	}
	if !validLanguage(language) {
		return errors.New("Invalid language")
	}
	old := a.state.Language
	a.state.Language = language
	if e := a.applySettings(folder, limit, connections, hp, hc, rules); e != nil {
		a.state.Language = old
		return e
	}
	return nil
}
