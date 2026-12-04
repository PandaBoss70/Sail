//go:build !windows && !darwin

package main

// Test implementation only; Windows build uses DPAPI.
func protectLocal(b []byte) ([]byte, error)   { return append([]byte(nil), b...), nil }
func unprotectLocal(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }
