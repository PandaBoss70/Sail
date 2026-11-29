package main

import (
	"errors"
	"os"
)

func (a *App) startupBk() startupBackend {
	if a.startupBackend != nil {
		return a.startupBackend
	}
	if platformStartup != nil {
		return platformStartup()
	}
	return nil
}

func (a *App) startupExe() string {
	if a.startupExePath != "" {
		return a.startupExePath
	}
	e, _ := os.Executable()
	return e
}

func (a *App) startupPortable() bool {
	if a.startupExePath != "" {
		return false
	}
	return portableCopy(executableDir())
}

// startupView is what the page sees: available (can be changed here),
// state off/on/other, and a short reason code when unavailable or unreadable.
func (a *App) startupView() map[string]interface{} {
	bk := a.startupBk()
	if bk == nil {
		return map[string]interface{}{"available": false, "state": "off", "reason": "system"}
	}
	if a.startupPortable() {
		return map[string]interface{}{"available": false, "state": "off", "reason": "portable"}
	}
	st, e := bk.Get()
	if e != nil {
		return map[string]interface{}{"available": false, "state": "off", "reason": "unreadable"}
	}
	if _, e := startupCommand(a.startupExe()); e != nil {
		return map[string]interface{}{"available": false, "state": st, "reason": "path"}
	}
	hidden := false
	if rb, ok := bk.(startupRaw); ok && st == "on" {
		if v, e := rb.Raw(); e == nil {
			hc, _ := startupHiddenCommand(a.startupExe())
			hidden = v == hc
		}
	}
	return map[string]interface{}{"available": true, "state": st, "hidden": hidden}
}

func (a *App) startupToken() string {
	v := a.startupView()
	return settingsToken([]interface{}{v["available"], v["state"], v["reason"], v["hidden"]})
}

func (a *App) saveStartup(on, hidden bool) error {
	bk := a.startupBk()
	if bk == nil {
		return errors.New("Starting with Windows is not available on this system")
	}
	if a.startupPortable() {
		return errors.New("A portable copy never changes Windows startup. Use the installed Sail to set this.")
	}
	build := startupCommand
	if hidden && on {
		build = startupHiddenCommand
	}
	cmd, e := build(a.startupExe())
	if e != nil {
		return e
	}
	// Turning OFF removes the value only when it is exactly this copy's own entry.
	// A different or unreadable entry (another copy, another program) is never deleted from here.
	if !on {
		cur, ge := bk.Get()
		if ge != nil {
			return errors.New("Windows startup could not be read, so it was not changed")
		}
		if cur == "off" {
			return nil
		}
		if cur != "on" {
			return errors.New("The Windows startup entry belongs to a different copy of Sail and was not changed")
		}
	}
	if e := bk.Set(cmd, on); e != nil {
		return errors.New("Windows startup could not be changed. Nothing was saved.")
	}
	st, e := bk.Get()
	if e != nil || (on && st != "on") || (!on && st == "on") {
		return errors.New("Windows startup could not be verified after the change")
	}
	return nil
}

func currentExecutable() string { e, _ := os.Executable(); return e }
