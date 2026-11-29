package main

// trayHidesWindow reports whether a window message should hide the window to its
// notification-area (tray) icon. kind is the window kind: "main", "progress", or another
// auxiliary window ("preflight", "quality", "complete").
//   - Main window: only the Close request (WM_CLOSE, 0x10). Minimize (WM_SIZE with
//     SIZE_MINIMIZED) stays on the taskbar like any other program.
//   - Separate progress window: both Close and Minimize hide it to its own tray icon.
//   - Review, video-quality and completion windows: Close really closes them (the process must end,
//     otherwise the pending request stays attached to a hidden window). Minimize hides them as before.
func trayHidesWindow(msg uint32, wparam uintptr, kind string) bool {
	if msg == 0x10 {
		return kind == "main" || kind == "progress"
	}
	return msg == 5 && wparam == 1 && kind != "main"
}
