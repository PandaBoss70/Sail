//go:build !windows

package main

import "errors"

func readWindowsProxySettings() (winProxySettings, error) {
	return winProxySettings{}, errors.New("The Windows system proxy is only available on Windows. Choose another proxy mode")
}

func readWindowsProxyUnavailableHere() bool { return true }
