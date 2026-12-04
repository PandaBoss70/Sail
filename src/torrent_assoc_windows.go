//go:build windows

package main

import (
	"errors"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const (
	assocMagnetProgID  = "Sail.Magnet"
	assocTorrentProgID = "Sail.Torrent"
	assocCapPath       = `Software\Sail\Capabilities`
	assocRegAppsPath   = `Software\RegisteredApplications`
	assocClasses       = `Software\Classes\`
)

type registryAssoc struct{}

func init() { platformAssoc = func() assocBackend { return registryAssoc{} } }

func assocRegString(path, name string) (string, bool) {
	k, e := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if e != nil {
		return "", false
	}
	defer k.Close()
	v, _, e := k.GetStringValue(name)
	return v, e == nil
}

func assocRegSet(path, name, value string) error {
	k, _, e := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if e != nil {
		return e
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}

// regDeleteTree removes a key and everything under it. A key that is not there is fine.
func assocRegDeleteTree(path string) {
	k, e := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS)
	if e != nil {
		return
	}
	names, _ := k.ReadSubKeyNames(-1)
	k.Close()
	for _, n := range names {
		assocRegDeleteTree(path + `\` + n)
	}
	registry.DeleteKey(registry.CURRENT_USER, path)
}

func (registryAssoc) Get(exe string) (string, error) {
	cmd := assocCommand(exe)
	v, ok := assocRegString(assocClasses+assocMagnetProgID+`\shell\open\command`, "")
	if !ok {
		return "off", nil
	}
	if strings.EqualFold(v, cmd) {
		return "on", nil
	}
	return "other", nil
}

func (registryAssoc) Set(exe string, on bool) error {
	cmd := assocCommand(exe)
	if !on {
		assocRegDeleteTree(assocClasses + assocMagnetProgID)
		assocRegDeleteTree(assocClasses + assocTorrentProgID)
		// The shared keys are touched only where they point to Sail.
		if v, ok := assocRegString(assocClasses+`magnet\shell\open\command`, ""); ok && isSailCommand(v) {
			assocRegDeleteTree(assocClasses + `magnet`)
		}
		if v, ok := assocRegString(assocClasses+`.torrent`, ""); ok && v == assocTorrentProgID {
			if k, e := registry.OpenKey(registry.CURRENT_USER, assocClasses+`.torrent`, registry.SET_VALUE); e == nil {
				k.DeleteValue("")
				k.Close()
			}
		}
		if k, e := registry.OpenKey(registry.CURRENT_USER, assocClasses+`.torrent\OpenWithProgids`, registry.SET_VALUE); e == nil {
			k.DeleteValue(assocTorrentProgID)
			k.Close()
		}
		assocRegDeleteTree(assocCapPath)
		registry.DeleteKey(registry.CURRENT_USER, `Software\Sail`)
		if k, e := registry.OpenKey(registry.CURRENT_USER, assocRegAppsPath, registry.SET_VALUE); e == nil {
			k.DeleteValue("Sail")
			k.Close()
		}
		notifyAssocChanged()
		return nil
	}
	steps := []struct{ path, name, value string }{
		{assocClasses + assocMagnetProgID, "", "URL:Magnet link (Sail)"},
		{assocClasses + assocMagnetProgID, "URL Protocol", ""},
		{assocClasses + assocMagnetProgID + `\shell\open\command`, "", cmd},
		{assocClasses + assocTorrentProgID, "", "BitTorrent file (Sail)"},
		{assocClasses + assocTorrentProgID + `\shell\open\command`, "", cmd},
		{assocClasses + `.torrent\OpenWithProgids`, assocTorrentProgID, ""},
		{assocCapPath, "ApplicationName", "Sail"},
		{assocCapPath, "ApplicationDescription", "Sail download manager"},
		{assocCapPath + `\UrlAssociations`, "magnet", assocMagnetProgID},
		{assocCapPath + `\FileAssociations`, ".torrent", assocTorrentProgID},
		{assocRegAppsPath, "Sail", assocCapPath},
	}
	for _, s := range steps {
		if e := assocRegSet(s.path, s.name, s.value); e != nil {
			return errors.New("Windows did not accept the change: " + e.Error())
		}
	}
	// Take the shared entries only when nobody else has them; otherwise Windows Default apps decides.
	if v, ok := assocRegString(assocClasses+`magnet\shell\open\command`, ""); !ok || isSailCommand(v) {
		assocRegSet(assocClasses+`magnet`, "", "URL:Magnet link")
		assocRegSet(assocClasses+`magnet`, "URL Protocol", "")
		assocRegSet(assocClasses+`magnet\shell\open\command`, "", cmd)
	}
	if v, ok := assocRegString(assocClasses+`.torrent`, ""); !ok || v == "" || v == assocTorrentProgID {
		assocRegSet(assocClasses+`.torrent`, "", assocTorrentProgID)
	}
	notifyAssocChanged()
	return nil
}

// isSailCommand is true for a command that opens a Sail.exe, so an older copy's entry can be replaced.
func isSailCommand(cmd string) bool {
	c := strings.ToLower(cmd)
	return strings.HasPrefix(c, `"`) && strings.Contains(c, `\sail.exe"`)
}

// notifyAssocChanged tells Windows to read the file and link associations again.
func notifyAssocChanged() {
	syscall.NewLazyDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
}
