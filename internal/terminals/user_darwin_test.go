package terminals

import (
	"errors"
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// Here the system says whose the programs are, and not the test. It only looks at them.
func TestProgramsOfRoot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Fatal("run this as another user than root")
	}
	list, err := unix.SysctlKinfoProcSlice("kern.proc.uid", 0)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := processes()
	if err != nil {
		t.Fatal(err)
	}
	refused := 0
	for i := range list {
		p := known(&list[i])
		if p.pid <= 1 {
			continue
		}
		o, err := open(p.identity)
		if errors.Is(err, errGone) {
			continue // it ended meanwhile
		}
		if err == nil {
			o.close()
			t.Error("one of root can be ended")
			continue
		}
		refused++
		if slices.ContainsFunc(mine, func(m process) bool { return m.identity == p.identity }) {
			t.Error("one of root is in the list")
		}
	}
	if refused == 0 {
		t.Error("there was none to try it with")
	}
	t.Logf("measured: %d programs of root are refused", refused)
}
