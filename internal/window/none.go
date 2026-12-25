//go:build darwin && !cgo

package window

import (
	"errors"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/window/page"
)

// Window is the window of Outpost, which needs cgo on macOS. Without it, there is neither an icon nor a window.
type Window = inside

// New gives one that never opens.
func New(c Config) *Window {
	var one sync.Mutex
	later := func(do func()) {
		go func() {
			one.Lock()
			defer one.Unlock()
			do()
		}()
	}
	return newInside(c, system{later: later, on: func() bool { return false },
		make: func(Config, Which, string, hears) (view, error) { return nil, errors.New("this build has no window") }}, page.HTML)
}
