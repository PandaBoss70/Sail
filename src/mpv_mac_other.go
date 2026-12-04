//go:build !darwin

package main

import (
	"context"
	"errors"
)

// The official mpv macOS build exists only on darwin; these keep the shared code compiling elsewhere.

func macMpvReleases([]toolProviderRelease) []ToolRelease { return nil }

func installMpvDarwin(context.Context, string, bool) error { return errors.New(errMpvMissing) }

func mpvMacPlayerPath() (string, bool, string) { return "", false, "" }

func mpvMacInstalledVersion() string { return "" }

func mpvMacIsInstalledCopy(string) bool { return false }

func verifyMacMpv() error { return errors.New(errMpvMissing) }

func mpvMacBlocked() string { return "" }
