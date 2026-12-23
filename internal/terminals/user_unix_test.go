//go:build !windows

package terminals

import (
	"os"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-ground-control/internal/protocol"
)

func TestAnotherUser(t *testing.T) {
	w := set(t)
	cmd, _ := w.start(w.version(installed), "yes", command(w.server+"/mcp/"+key())...)
	found := w.look()
	if len(found) != 1 {
		t.Fatalf("%+v", found)
	}
	user = func() int { return os.Getuid() + 1 }
	defer func() { user = os.Getuid }()
	if len(w.look()) != 0 {
		t.Error("found one of another user")
	}
	how, err := w.f.End(t.Context(), found[0])
	user = os.Getuid // Runs needs that too: a Mac only lists the programs of one user
	if how != protocol.NotClosed || err == nil || !strings.Contains(err.Error(), "another user") || !Runs(cmd) {
		t.Errorf("one of another user: %s, %v, and it runs: %v", how, err, Runs(cmd))
	}
	// Nothing but the user was in the way, and it got no signal
	w.ends(found[0], protocol.Closed)
}
