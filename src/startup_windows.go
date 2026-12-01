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
	st := startupStateOf(v, currentExecutable())
	// Turned off in Task Manager or Windows Settings: the entry is still there, but Windows will not start it. Show it as off.
	if st == "on" && startupDisabledByUser() {
		return "off", nil
	}
	return st, nil
}

func startupDisabledByUser() bool {
	k, e := registry.OpenKey(registry.CURRENT_USER, startupApprovedPath, registry.QUERY_VALUE)
	if e != nil {
		return false
	}
	defer k.Close()
	b, _, e := k.GetBinaryValue(runValueName())
	return e == nil && startupApprovedDisabled(b)
}

// startupApprove sets the Task Manager switch of this entry to enabled (on) or removes its record (off).
func startupApprove(on bool) {
	k, _, e := registry.CreateKey(registry.CURRENT_USER, startupApprovedPath, registry.SET_VALUE)
	if e != nil {
		return
	}
	defer k.Close()
	if on {
		k.SetBinaryValue(runValueName(), startupApprovedEnabledValue())
	} else {
		k.DeleteValue(runValueName())
	}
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
		startupApprove(false)
		return nil
	}
	if e := k.SetStringValue(runValueName(), command); e != nil {
		return e
	}
	// Turning the option on in Sail also turns it back on in Task Manager when it was switched off there.
	startupApprove(true)
	return nil
}
