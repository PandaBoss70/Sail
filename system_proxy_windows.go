//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

var errSystemProxyRead = errors.New("The Windows proxy setting could not be read. Choose another proxy mode")

func regString(k registry.Key, name string) (string, error) {
	v, _, e := k.GetStringValue(name)
	if e == registry.ErrNotExist {
		return "", nil
	}
	if e != nil {
		return "", errSystemProxyRead
	}
	return v, nil
}

// Reads HKCU Internet Settings, the HKCU DefaultConnectionSettings flags and the HKLM machine-wide policy. Only a value that is truly
// absent counts as empty; any other error (access, wrong type) is returned and the request then fails instead of going direct. Not
// validated on native Windows yet. Not detected: an active dial-up or VPN connection with its own settings.
func readWindowsProxySettings() (winProxySettings, error) {
	var s winProxySettings
	if pk, e := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Policies\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE); e == nil {
		v, _, ve := pk.GetIntegerValue("ProxySettingsPerUser")
		pk.Close()
		if ve == nil && v == 0 {
			s.MachineWide = true
		} else if ve != nil && ve != registry.ErrNotExist {
			return s, errSystemProxyRead
		}
	} else if e != registry.ErrNotExist {
		return s, errSystemProxyRead
	}
	k, e := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if e != nil {
		return s, errSystemProxyRead
	}
	defer k.Close()
	if v, _, e := k.GetIntegerValue("ProxyEnable"); e == nil {
		s.Enabled = v != 0
	} else if e != registry.ErrNotExist {
		return s, errSystemProxyRead
	}
	if s.Server, e = regString(k, "ProxyServer"); e != nil {
		return s, e
	}
	if s.Override, e = regString(k, "ProxyOverride"); e != nil {
		return s, e
	}
	if s.AutoConfigURL, e = regString(k, "AutoConfigURL"); e != nil {
		return s, e
	}
	ck, e := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings\Connections`, registry.QUERY_VALUE)
	if e == nil {
		defer ck.Close()
		b, _, ve := ck.GetBinaryValue("DefaultConnectionSettings")
		if ve == nil {
			if s.ConnectionFlags, ve = connectionSettingsFlags(b); ve != nil {
				return s, errSystemProxyRead
			}
		} else if ve != registry.ErrNotExist {
			return s, errSystemProxyRead
		}
	} else if e != registry.ErrNotExist {
		return s, errSystemProxyRead
	}
	return s, nil
}

func readWindowsProxyUnavailableHere() bool { return false }
