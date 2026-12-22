//go:build unix

package background

import "syscall"

// apart gives it a session of its own, so that it doesn't end with the terminal.
func apart() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }
