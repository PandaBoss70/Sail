//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`

type runKeyStartup struct{}

func runValueName() string { return "Sail" }

// The name earlier builds used. It is removed whenever the startup entry is written or cleared.
const oldRunValueName = "SailDownloads-guest"

func init() { platformStartup = func() startupBackend { return runKeyStartup{} } }

func (runKeyStartup) Get() (string, error) {
	k, e := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if e != nil {
		if errors.Is(e, registry.ErrNotExist) {
			return "off", nil
		}
		return "", e
	}
	defer k.Close()
	v, _, e := k.GetStringValue(runValueName())
	if e != nil {
		if errors.Is(e, registry.ErrNotExist) {
			return "off", nil
		}
		return "", e
	}
	return startupStateOf(v, currentExecutable()), nil
}

func (runKeyStartup) Raw() (string, error) {
	k, e := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if e != nil {
		return "", e
	}
	defer k.Close()
	v, _, e := k.GetStringValue(runValueName())
	return v, e
}

func (runKeyStartup) Set(command string, on bool) error {
	k, _, e := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if e != nil {
		return e
	}
	defer k.Close()
	k.DeleteValue(oldRunValueName)
	if !on {
		if e := k.DeleteValue(runValueName()); e != nil && !errors.Is(e, registry.ErrNotExist) {
			return e
		}
		return nil
	}
	return k.SetStringValue(runValueName(), command)
}
