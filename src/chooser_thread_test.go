package main

import (
	"errors"
	"testing"
)

func TestOnWindowThread(t *testing.T) {
	cases := []struct {
		name   string
		thread uint64
		window uint64
		want   bool
	}{
		{"the thread that owns the window", 4242, 4242, true},
		{"a thread of its own", 4243, 4242, false},
		{"the window thread is not known yet", 4242, 0, false},
	}
	for _, c := range cases {
		if got := onWindowThread(c.thread, c.window); got != c.want {
			t.Errorf("%s: onWindowThread(%d, %d) = %v, want %v", c.name, c.thread, c.window, got, c.want)
		}
	}
}

func TestDecideFolderStep(t *testing.T) {
	dialogError := errors.New("Folder browser could not open. Enter an absolute path instead.")
	cases := []struct {
		name    string
		first   bool
		attempt folderAttempt
		want    folderStep
	}{
		{"a chosen folder from another thread is the answer", true, folderAttempt{Thread: 7, Path: `C:\Users\Ziad\Downloads`}, folderUse},
		{"a chosen folder on the second attempt is the answer", false, folderAttempt{Thread: 7, Path: `C:\Users\Ziad\Downloads`}, folderUse},
		{"a cancel from another thread is the answer", true, folderAttempt{Thread: 7, Cancelled: true}, folderUse},
		{"a cancel on the second attempt is the answer", false, folderAttempt{Thread: 7, Cancelled: true}, folderUse},
		{"the first attempt on the window thread is retried", true, folderAttempt{Thread: 42, WindowThread: true}, folderRetry},
		{"the second attempt on the window thread falls back", false, folderAttempt{Thread: 42, WindowThread: true}, folderFallback},
		{"a clash with the window thread beats an empty result", false, folderAttempt{Thread: 42, WindowThread: true, Cancelled: true}, folderFallback},
		{"a COM setup failure falls back", true, folderAttempt{Thread: 7, COMFailed: true}, folderFallback},
		{"a COM setup failure on the second attempt falls back", false, folderAttempt{Thread: 7, COMFailed: true}, folderFallback},
		{"a dialog error falls back", true, folderAttempt{Thread: 7, Err: dialogError}, folderFallback},
		{"no path and no cancel falls back", true, folderAttempt{Thread: 7}, folderFallback},
		{"no path and no cancel on the second attempt falls back", false, folderAttempt{Thread: 7}, folderFallback},
	}
	for _, c := range cases {
		if got := decideFolderStep(c.first, c.attempt); got != c.want {
			t.Errorf("%s: decideFolderStep(%v, %+v) = %v, want %v", c.name, c.first, c.attempt, got, c.want)
		}
	}
}

func TestFolderAttemptDescribe(t *testing.T) {
	cases := []struct {
		attempt folderAttempt
		want    string
	}{
		{folderAttempt{WindowThread: true}, "landed on the main window thread"},
		{folderAttempt{COMFailed: true}, "COM setup failed"},
		{folderAttempt{Err: errors.New("boom")}, "error: boom"},
		{folderAttempt{Cancelled: true}, "cancelled"},
		{folderAttempt{}, "no path and no cancel"},
		{folderAttempt{Path: `C:\Users`}, "chose a folder"},
	}
	for _, c := range cases {
		if got := c.attempt.describe(); got != c.want {
			t.Errorf("describe() = %q, want %q", got, c.want)
		}
	}
}
