package main

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"strconv"
	"time"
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

// Linux: modification time only, never ctime/birth time. Keep access time at
// write time with UTIME_OMIT; AT_EMPTY_PATH binds the already-open handle.
func setOpenFileServerDate(f *os.File, when time.Time) error {
	st := &unix.Stat_t{}
	if e := unix.Fstat(int(f.Fd()), st); e != nil {
		return e
	}
	if st.Nlink != 1 {
		return errors.New("Server date requires a single-link regular publishing stage")
	}
	return unix.UtimesNanoAt(int(f.Fd()), "", []unix.Timespec{{Nsec: unix.UTIME_OMIT}, unix.NsecToTimespec(when.UnixNano())}, 0x1000)
}

func linkOpenServerDateStage(f *os.File, stage, final string) error {
	return unix.Linkat(unix.AT_FDCWD, "/proc/self/fd/"+strconv.FormatUint(uint64(f.Fd()), 10), unix.AT_FDCWD, final, unix.AT_SYMLINK_FOLLOW)
}
