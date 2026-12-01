//go:build darwin

package main

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func openServerDateStage(path string) (*os.File, error) {
	fd, e := unix.Open(path, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), path)
	st := &unix.Stat_t{}
	if e = unix.Fstat(fd, st); e != nil {
		f.Close()
		return nil, e
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		f.Close()
		return nil, errors.New("Server date requires a single-link regular publishing stage")
	}
	return f, nil
}

// macOS: modification time only, never ctime/birth time, set through the open handle with futimes. futimes has no
// UTIME_OMIT, so the access time is written back as read from the same handle; futimes carries microseconds, so an
// access time finer than a microsecond is truncated to the microsecond (the documented gap against Linux).
func setOpenFileServerDate(f *os.File, when time.Time) error {
	st := &unix.Stat_t{}
	if e := unix.Fstat(int(f.Fd()), st); e != nil {
		return e
	}
	if st.Nlink != 1 {
		return errors.New("Server date requires a single-link regular publishing stage")
	}
	return unix.Futimes(int(f.Fd()), []unix.Timeval{unix.NsecToTimeval(st.Atim.Nano()), unix.NsecToTimeval(when.UnixNano())})
}

// linkOpenServerDateStage gives the inode behind f the name final without replacing anything (see linkStageNoReplace for
// how the handle is bound on macOS and the gap that remains).
func linkOpenServerDateStage(f *os.File, stage, final string) error {
	return linkStageNoReplace(f, final)
}
