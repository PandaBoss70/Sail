//go:build windows

package main

import (
	"fmt"
	"golang.org/x/sys/windows"
)

func ensureDynamicSpace(path string, needed uint64) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	var free, total, all uint64
	if e = windows.GetDiskFreeSpaceEx(p, &free, &total, &all); e != nil {
		return e
	}
	if free < needed {
		return fmt.Errorf("Not enough free space for dynamic data: need %d bytes", needed)
	}
	return nil
}

func sameDynamicVolume(a, b string) (bool, error) {
	resolve := func(path string) (string, error) {
		p, e := windows.UTF16PtrFromString(path)
		if e != nil {
			return "", e
		}
		mount := make([]uint16, 32768)
		if e = windows.GetVolumePathName(p, &mount[0], uint32(len(mount))); e != nil {
			return "", e
		}
		volume := make([]uint16, 32768)
		if e = windows.GetVolumeNameForVolumeMountPoint(&mount[0], &volume[0], uint32(len(volume))); e != nil {
			return "", e
		}
		return windows.UTF16ToString(volume), nil
	}
	left, e := resolve(a)
	if e != nil {
		return false, e
	}
	right, e := resolve(b)
	if e != nil {
		return false, e
	}
	return left == right, nil
}

func freeDynamicSpace(path string) (uint64, error) {
	p16, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return 0, e
	}
	var free, total, all uint64
	if e = windows.GetDiskFreeSpaceEx(p16, &free, &total, &all); e != nil {
		return 0, e
	}
	return free, nil
}
