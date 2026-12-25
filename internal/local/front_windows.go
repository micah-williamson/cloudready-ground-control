package local

import "golang.org/x/sys/windows"

var allow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")

// letForward passes on the right to bring a window to the front. Windows gives it to the program that the person started, and that isn't the one with the window.
func letForward() {
	const any = ^uintptr(0)
	allow.Call(any)
}
