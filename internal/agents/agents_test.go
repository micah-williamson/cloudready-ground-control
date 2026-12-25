package agents

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestAnywhere(t *testing.T) {
	for _, one := range []struct {
		by      string
		sandbox protocol.Sandbox
		want    bool
	}{{"", protocol.SandboxOff, true}, {"", protocol.SandboxOn, false}, {"", protocol.SandboxNone, false}, {"", "", false},
		{"Nora Lindqvist", protocol.SandboxOff, false}, {"Nora Lindqvist", protocol.SandboxOn, false}, {"Nora Lindqvist", protocol.SandboxNone, false}} {
		if got := (Job{By: one.by, Sandbox: one.sandbox}).Anywhere(); got != one.want {
			t.Errorf("%q with the sandbox %q: %v", one.by, one.sandbox, got)
		}
	}
}
