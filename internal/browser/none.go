//go:build !linux && !darwin

package browser

import (
	"context"

	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
)

// Supported says whether a window can have a sandbox on this system.
const Supported = false

func start(context.Context, Config, Server, int) (window, error) { return nil, ErrNone }

// Problems says nothing here, because there is no window that could lack something.
func Problems([]string) []sandbox.Problem { return nil }

// Hook has nothing to do here.
func Hook() {}
