//go:build !windows

package terminals

import (
	"os"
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
	if how, _ := w.f.End(t.Context(), found[0]); how == protocol.Closed || !Runs(cmd) {
		t.Error("ended one of another user")
	}
}
