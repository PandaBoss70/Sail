package main

// taskbarProgressFlags maps the page's progress state to the Windows taskbar state (0 none, 1 indeterminate, 2 normal).
func taskbarProgressFlags(state string) uint32 {
	switch state {
	case "normal":
		return 2
	case "indeterminate":
		return 1
	}
	return 0
}
