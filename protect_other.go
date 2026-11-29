//go:build !windows

package main

// Test implementation only; Windows guest uses DPAPI.
func protectLocal(b []byte) ([]byte, error)   { return append([]byte(nil), b...), nil }
func unprotectLocal(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }
