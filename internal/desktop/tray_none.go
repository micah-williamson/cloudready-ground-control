//go:build darwin && !cgo

package desktop

import "github.com/micah-williamson/cloudready-ground-control/internal/control"

// Show only waits: on a Mac the icon needs cgo.
func (Desktop) Show(over <-chan struct{}, _ *control.Control, _ func()) { <-over }

func missing() string { return "this program was built without it. Build it on a Mac, with cgo" }
