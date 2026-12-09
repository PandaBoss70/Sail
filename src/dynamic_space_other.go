//go:build !windows

package main

import (
	"fmt"
	"golang.org/x/sys/unix"
)

func ensureDynamicSpace(path string, needed uint64) error {
	var stat unix.Statfs_t
	if e := unix.Statfs(path, &stat); e != nil {
		return e
	}
	if stat.Bsize <= 0 {
		return fmt.Errorf("Cannot determine available dynamic workspace space")
	}
	block := uint64(stat.Bsize)
	available := uint64(stat.Bavail)
	// Divide needed instead of multiplying available, avoiding overflow.
	required := needed / block
	if needed%block != 0 {
		required++
	}
	if available < required {
		return fmt.Errorf("Not enough free space for dynamic data: need %d bytes", needed)
	}
	return nil
}

func sameDynamicVolume(a, b string) (bool, error) {
	var left, right unix.Stat_t
	if e := unix.Stat(a, &left); e != nil {
		return false, e
	}
	if e := unix.Stat(b, &right); e != nil {
		return false, e
	}
	return left.Dev == right.Dev, nil
}

func freeDynamicSpace(path string) (uint64, error) {
	var stat unix.Statfs_t
	if e := unix.Statfs(path, &stat); e != nil {
		return 0, e
	}
	if stat.Bsize <= 0 {
		return 0, fmt.Errorf("Cannot determine available dynamic workspace space")
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
