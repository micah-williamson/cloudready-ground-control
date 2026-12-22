//go:build !windows

package remote

import (
	"os/exec"
	"syscall"
)

// apart takes it away from the terminal, where ssh would ask for a password. What it started ends with it.
func apart(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
