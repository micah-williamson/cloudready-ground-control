//go:build windows || darwin

package systray

// SetOnPressed does nothing here yet. See systray_unix.go.
func SetOnPressed(func(x, y int)) {}
