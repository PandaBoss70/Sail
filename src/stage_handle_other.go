//go:build !linux && !windows && !darwin

package main

import (
	"errors"
	"os"
	"syscall"
)

func openExclusiveStage(dir, name string) (*os.File, error) {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// No handle-bound non-replacing publish is implemented on this platform.
func linkStageNoReplace(f *os.File, final string) error { return errors.ErrUnsupported }

func isCrossDevice(e error) bool { return errors.Is(e, syscall.EXDEV) }

// No-follow open is not implemented on this platform: refuse rather than follow a link.
func openPartForPublish(path string, flags int) (*os.File, error) { return nil, errors.ErrUnsupported }

func openUnnamedStage(dir string) (*os.File, bool) { return nil, false }

func reopenReadOnly(f *os.File) (*os.File, error) { return nil, errors.ErrUnsupported }

func openOutputForCheck(path string) (*os.File, error) { return nil, errors.ErrUnsupported }

func openExclusiveVerifyCopy(dir, name string) (*os.File, error) { return nil, errors.ErrUnsupported }

// linkPathNoReplace gives the file at stage the extra name final with a hard link; it never replaces final.
func linkPathNoReplace(stage, final string) error { return os.Link(stage, final) }
