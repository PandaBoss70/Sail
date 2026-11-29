package main

import (
	"errors"
	"net/http"
	"strings"
)

const defaultManualUserAgent = "SailDownloads/0.1"

func normalizeManualUserAgent(value string) (string, error) {
	if len(value) > 512 {
		return "", errors.New("User agent must be at most 512 printable ASCII characters")
	}
	for _, c := range value {
		if c < 32 || c > 126 {
			return "", errors.New("User agent must be at most 512 printable ASCII characters")
		}
	}
	return strings.TrimSpace(value), nil
}
func (a *App) saveManualUserAgent(value string) error {
	value, e := normalizeManualUserAgent(value)
	if e != nil {
		return e
	}
	old := a.state.ManualUserAgent
	a.state.ManualUserAgent = value
	if e = a.save(); e != nil {
		a.state.ManualUserAgent = old
		return e
	}
	return nil
}
func manualUserAgent(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultManualUserAgent
	}
	return value
}
func setDownloadUserAgent(req *http.Request, value string) {
	req.Header.Set("User-Agent", manualUserAgent(value))
}
