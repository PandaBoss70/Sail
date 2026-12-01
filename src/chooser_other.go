//go:build !windows && !darwin

package main

import "errors"

func chooseFolder(initial string) (string, error) {
	return "", errors.New("Folder browser is available in the Windows app. Enter an absolute path instead.")
}
