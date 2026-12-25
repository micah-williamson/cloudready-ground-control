//go:build darwin && cgo

package desktop

import "github.com/oknormal/cloudready-outpost/internal/systray"

func missing() string { return "" }

func ready(<-chan struct{}) bool { return true }

// iconDoes says what a press on the icon does.
func iconDoes(f func(x, y int)) { systray.SetOnPressed(f) }

func token() string { return "" }

func gnome() bool { return false }

func light() bool { return false } // the menu bar colours the icon by itself
