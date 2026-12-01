//go:build !linux && !windows && !darwin

package main

import (
	"errors"
	"os"
	"time"
)

func setOpenFileServerDate(*os.File, time.Time) error {
	return errors.New("Server file dates are not supported on this platform")
}

func openServerDateStage(string) (*os.File, error) {
	return nil, errors.New("Server file dates are not supported on this platform")
}

func linkOpenServerDateStage(*os.File, string, string) error {
	return errors.New("Server file dates are not supported on this platform")
}
