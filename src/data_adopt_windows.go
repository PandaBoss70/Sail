//go:build windows

package main

import (
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

func recordedInstallDataDir() string {
	k, e := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\Sail`, registry.QUERY_VALUE)
	if e != nil {
		return ""
	}
	defer k.Close()
	loc, _, e := k.GetStringValue("InstallLocation")
	if e != nil || !filepath.IsAbs(loc) {
		return ""
	}
	return filepath.Join(loc, "SailData")
}
