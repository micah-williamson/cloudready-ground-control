//go:build !linux && !darwin

package sandbox

import (
	"context"
	"errors"
	"os/exec"
)

// There is no sandbox here yet. A native one for Windows implements Box, and New returns it.
func New(Config) (Box, error) { return nil, ErrNone }

func Problems(context.Context) []Problem {
	return []Problem{{What: "This system has no sandbox"}}
}

func kill(cmd *exec.Cmd)                     { cmd.Process.Kill() }
func runInside(string, []string) error       { return errors.New("unknown") }
func (in *inside) enter(payload, bool) error { return ErrNone }

func (p payload) exec() error { return ErrNone } // Only for Linux
