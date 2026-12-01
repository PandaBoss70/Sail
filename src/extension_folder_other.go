//go:build !darwin

package main

import "errors"

// Only the macOS app ships the extension inside a bundle that has to be copied out.
func extensionFolderForUser(dataDir string) (string, error) {
	return "", errors.New("The browser extension folder is next to the program on this system.")
}
