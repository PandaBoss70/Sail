//go:build windows

package main

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

// Standard "asterisk" system sound (MB_ICONASTERISK). No files are read and
// no audio is bundled. This path is not validated on native Windows yet.
func playSystemSound(kind int) {
	proc := syscall.NewLazyDLL("user32.dll").NewProc("MessageBeep")
	code := map[int]uintptr{soundDone: 0x40, soundFailed: 0x10, soundQueueStart: 0, soundQueueEnd: 0x30}[kind]
	proc.Call(code)
}

// PlaySoundW from a file the app validated (SND_ASYNC|SND_NODEFAULT|SND_FILENAME). Not validated on native Windows yet.
func playWavFile(path string) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return
	}
	syscall.NewLazyDLL("winmm.dll").NewProc("PlaySoundW").Call(uintptr(unsafe.Pointer(p)), 0, 0x20000|0x1|0x2)
}

// GetDriveTypeW on the volume root: DRIVE_REMOTE (4) or an unknown type is refused. Not validated on native Windows yet.
func soundPathIsRemote(p string) bool {
	root := filepath.VolumeName(p) + `\`
	r, e := syscall.UTF16PtrFromString(root)
	if e != nil {
		return true
	}
	t, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW").Call(uintptr(unsafe.Pointer(r)))
	return t == 4 || t == 0 || t == 1
}
