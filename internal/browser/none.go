//go:build !linux && !darwin

package browser

import "context"

// Supported says whether a window can have a sandbox on this system.
const Supported = false

func start(context.Context, Config, Server, int) (window, error) { return nil, ErrNone }

// Hook has nothing to do here.
func Hook() {}
