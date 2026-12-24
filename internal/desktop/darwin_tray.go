//go:build darwin && cgo

package desktop

func missing() string { return "" }

func ready(<-chan struct{}) bool { return true }

func light() bool { return false } // the menu bar colours the icon by itself
