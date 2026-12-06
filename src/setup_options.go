package main

import "strings"

// Setup (the installer) switches Start with Windows and the magnet/.torrent association through Sail itself, so it
// writes exactly the entries Sail's own settings page writes. Usage: Sail.exe --sail-setup-option startup|torrents on|off
const setupOptionFlag = "--sail-setup-option"

func setupOptionRequested(args []string) bool {
	return len(args) == 4 && args[1] == setupOptionFlag
}

// runSetupOption returns the process exit code: 0 done, 1 refused or failed.
func runSetupOption(name, value string) int {
	on := strings.EqualFold(value, "on")
	if !on && !strings.EqualFold(value, "off") {
		return 1
	}
	a := &App{}
	var e error
	switch name {
	case "startup":
		e = a.saveStartup(on, false)
	case "torrents":
		e = a.assocSet(on)
	default:
		return 1
	}
	if e != nil {
		sailLogC("SETUP", "option %s %s failed: %v", name, value, e)
		return 1
	}
	return 0
}

