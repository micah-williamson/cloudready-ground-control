//go:build !linux && !darwin && !windows

package sandbox

import (
	"errors"
	"testing"
)

func TestNoSandboxHere(t *testing.T) {
	if _, err := New(Config{}); !errors.Is(err, ErrNone) {
		t.Error(err)
	}
	if len(Problems(t.Context())) == 0 {
		t.Error("nobody is told")
	}
}
