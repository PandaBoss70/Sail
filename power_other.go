//go:build !windows

package main

const powerSupported = false

func platformKeepAwake(on bool) {}

func platformArmWake(unix int64) error { return nil }
