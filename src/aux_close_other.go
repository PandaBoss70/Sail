//go:build !windows

package main

func postCloseWindow(hwnd uintptr) {}
