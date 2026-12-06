//go:build windows

package main

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// After an in-app update, the version shown in Windows "Installed apps" is brought up to date. Only the entry that Setup
// made for this very folder is touched; a portable copy changes nothing.
func refreshInstalledVersion() {
	defer func() { _ = recover() }()
	k, e := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\Sail`, registry.QUERY_VALUE|registry.SET_VALUE)
	if e != nil {
		return
	}
	defer k.Close()
	loc, _, e := k.GetStringValue("InstallLocation")
	if e != nil || !strings.EqualFold(filepath.Clean(loc), filepath.Clean(executableDir())) {
		return
	}
	if cur, _, e := k.GetStringValue("DisplayVersion"); e == nil && cur == fullVersion() {
		return
	}
	k.SetStringValue("DisplayVersion", fullVersion())
}
