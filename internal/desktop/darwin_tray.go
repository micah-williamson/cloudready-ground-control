//go:build darwin && cgo

package desktop

func missing() string { return "" }

func ready(<-chan struct{}) bool { return true }

// onPressed says what a click on the icon does, once there is a window here.
func onPressed(func(x, y int)) {}

func light() bool { return false } // the menu bar colours the icon by itself
