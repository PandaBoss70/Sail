//go:build !windows && !darwin

package main

func singleInstance() (func(), error) { return func() {}, nil }

// singleInstanceIn is the data-folder lock; only macOS takes one (see instance_darwin.go).
func singleInstanceIn(dir string) (func(), error) { return func() {}, nil }
