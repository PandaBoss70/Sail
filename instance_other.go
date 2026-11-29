//go:build !windows

package main

func singleInstance() (func(), error) { return func() {}, nil }
