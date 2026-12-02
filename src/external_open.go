package main

import (
	"errors"
	"net/url"
	"strings"
)

// openBrowserFn starts the default browser. A test replaces it.
var openBrowserFn = openBrowser

// cleanExternalURL accepts only plain http(s) addresses, so the page can never make Sail start a program or open a file.
func cleanExternalURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, "\x00\r\n\t \"<>^`{|}\\") {
		return "", errors.New("That link cannot be opened.")
	}
	u, e := url.Parse(raw)
	if e != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", errors.New("That link cannot be opened.")
	}
	return u.String(), nil
}
