//go:build !windows

package main

func playSystemSound(kind int) {}

func playWavFile(path string) {}

func soundPathIsRemote(string) bool { return false }
