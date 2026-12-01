package main

import (
	"errors"
	"path/filepath"
	"strings"
)

// Start with Windows. The registry entry is the only truth (nothing is saved in
// Sail's own state), so a setting can never disagree with what Windows will do.
// Opt-in, current user only (no administrator), one value, and Sail never
// writes it unless the user turns it on in Settings. Windows source is
// cross-compiled only and NOT validated on native Windows.
//
// By default, starting at sign-in opens Sail's normal window. A separate opt-in
// (startupHiddenArg added to the same command) starts it in the tray instead;
// if the tray icon cannot be created the window is shown, so no invisible
// process is left running. Existing entries keep their meaning.
type startupBackend interface {
	// state is "off", "on" (value equals this program's command) or "other"
	// (a value of that name exists and points somewhere else, e.g. a moved copy).
	Get() (state string, err error)
	// Set(true) writes the command; Set(false) removes the value.
	Set(command string, on bool) error
}

// platformStartup is nil where there is no Run key.
var platformStartup func() startupBackend

const startupArg = "--sail-startup"
const startupHiddenArg = "--sail-startup-hidden"

// startupRaw is implemented by backends that can return the stored command.
type startupRaw interface{ Raw() (string, error) }

// startupStateOf classifies a stored Run value for this program.
func startupStateOf(v, exe string) string {
	if p, e := startupCommand(exe); e == nil {
		if v == p || v == p+" "+startupHiddenArg {
			return "on"
		}
	}
	return "other"
}

// startupHiddenCommand is the opt-in command: same entry, one extra argument.
func startupHiddenCommand(exe string) (string, error) {
	c, e := startupCommand(exe)
	if e != nil {
		return "", e
	}
	return c + " " + startupHiddenArg, nil
}

// startHiddenRequested is true only for a sign-in start that asked for hidden.
func startHiddenRequested(args []string) bool {
	return len(args) == 3 && args[1] == startupArg && args[2] == startupHiddenArg
}

// Hidden start: the tray attach is retried from the window's own message loop (once a second, hiddenTrayTries
// attempts) because the taskbar may not exist yet at sign-in. When the attempts run out without an icon the window is
// shown, so no invisible process is left running.
const hiddenTrayTries = 30

// hiddenTrayStep says what to do after tray attempt number n (1-based): "keep" (icon exists, stay hidden),
// "retry" or "show" (give up and show the window).
func hiddenTrayStep(n int, trayOK bool) string {
	switch {
	case trayOK:
		return "keep"
	case n >= hiddenTrayTries:
		return "show"
	}
	return "retry"
}

// startupCommand builds the quoted command stored in the Run key. It refuses
// anything that could split into extra arguments or smuggle another command.
func startupCommand(exe string) (string, error) {
	if exe == "" || !filepath.IsAbs(exe) && !isWindowsAbs(exe) {
		return "", errors.New("Sail could not find its own full path")
	}
	for _, r := range exe {
		if r < 0x20 || r == '"' || r == '%' || r == '\x7f' {
			return "", errors.New("This program path cannot be used for startup")
		}
	}
	if strings.HasPrefix(exe, `\\`) {
		return "", errors.New("Startup from a network or extended-length path is not supported")
	}
	return `"` + exe + `" ` + startupArg, nil
}

func isWindowsAbs(p string) bool {
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z')
}

// portableMarker next to the program marks a portable copy: no registry writes.
const portableMarker = "sail-portable.txt"

// Windows records the Startup apps switch of Task Manager and Settings under
// HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run, one binary value per Run entry (same name).
// Not verified on a real Windows here. As far as known: 12 bytes; the first byte is 02 or 06 when the entry is enabled
// and 03 or 07 (lowest bit set) when the user turned it off, followed by the time it was turned off. No value means enabled.
const startupApprovedPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`

// startupApprovedDisabled reports whether a StartupApproved value says "disabled". Anything unreadable or empty counts as
// enabled, so Sail never claims an entry is off because of data it does not understand.
func startupApprovedDisabled(data []byte) bool {
	return len(data) > 0 && data[0]&1 == 1
}

// startupApprovedEnabledValue is what Sail writes when the user turns the option on: the "enabled" flag, no time.
func startupApprovedEnabledValue() []byte { return append([]byte{2, 0, 0, 0}, make([]byte, 8)...) }
