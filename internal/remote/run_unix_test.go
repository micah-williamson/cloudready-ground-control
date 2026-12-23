//go:build !windows

package remote

import (
	"testing"
	"time"
)

// ssh does this with ControlPersist: it goes on after git ended, and still has its output.
func TestSomethingStaysAfterGit(t *testing.T) {
	r := &Remotes{own: t.TempDir()}
	begun := time.Now()
	said, err := r.run(t.Context(), "sh", []string{"-c", "echo pushed; sleep 20 &"})
	if said != "pushed\n" || err != nil {
		t.Errorf("%q %v", said, err)
	}
	if took := time.Since(begun); took > 15*time.Second {
		t.Errorf("it waited for what stayed: %v", took)
	}
}
