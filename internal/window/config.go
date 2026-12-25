package window

import (
	"path/filepath"
	"time"
)

// Program is the file with the window on Linux. It is in the same folder as Outpost, and from the same release.
const Program = "outpost-window"

// Times are how long things can take.
type Times struct {
	Start time.Duration // until the window could open, after its program or its web view was started
	Open  time.Duration // until it is open
	Idle  time.Duration // for how long that stays after the windows were closed, so that they open at once the next time
}

// Usual are the times outside of tests.
var Usual = Times{Start: 20 * time.Second, Open: 5 * time.Second, Idle: 5 * time.Minute}

// Icon is the variable with the file of the icon that the window has on Linux.
const Icon = "OUTPOST_WINDOW_ICON"

// Config is what a Window works with. That is one for both windows.
type Config struct {
	Version string // of Outpost
	Times   Times
	// Icon is the file with the icon of the settings, for the taskbar or the Dock. They are fine without one. On Linux, Environment has it.
	Icon string
	// Program is the full path of outpost-window. Only on Linux.
	Program string
	// Environment gives the variables for a program that shows something, or nil when there is no screen. Only on Linux.
	Environment func() []string
	// Folder is one that only the window has, in that of Outpost. Only Windows needs it: its web view can't be without one. It is gone after End.
	Folder string
	// Act does what was pressed. It only gets what State.Allows, one at a time. Nothing else is heard until it returns, and it must not call End.
	Act func(in Which, a Action)
	// Shown is called when a window opened and when it closed, however that came. It must not call End or Open.
	Shown func(in Which, open bool)
	// Lost is called once when they can't open any more. Then the menu takes over.
	Lost func(error)
	Log  func(string, ...any)
}

// Beside gives the path of the window for the program of Outpost.
func Beside(outpost string) string { return filepath.Join(filepath.Dir(outpost), Program) }
