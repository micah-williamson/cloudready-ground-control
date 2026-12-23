package terminals

import (
	"os/exec"
	"slices"
)

// Stranger makes it find programs that this test started. Otherwise they count as those of Ground Control.
func (f *Finder) Stranger() *Finder {
	f.self = -1
	return f
}

// Runs says whether a program that a test started is still there.
func Runs(cmd *exec.Cmd) bool {
	all, _ := processes()
	return slices.ContainsFunc(all, func(p process) bool { return p.pid == cmd.Process.Pid })
}
