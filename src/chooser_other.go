//go:build !windows

package main

import "errors"

// currentThreadID is only meaningful on Windows. Zero means the main window thread is unknown.
func currentThreadID() uint64 { return 0 }

// folderAttemptOnOwnThread reports that there is no picker here, so chooseFolder falls back to the
// message this platform has always returned.
func folderAttemptOnOwnThread(initial string) folderAttempt {
	return folderAttempt{COMFailed: true}
}

func chooseFolderHere(initial string) (string, error) {
	return "", errors.New("Folder browser is available in the Windows app. Enter an absolute path instead.")
}
