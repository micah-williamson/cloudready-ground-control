package background

import "syscall"

// apart starts it without a console, so that it doesn't end with the terminal.
func apart() *syscall.SysProcAttr {
	const detached = 0x8 // DETACHED_PROCESS
	return &syscall.SysProcAttr{CreationFlags: detached | syscall.CREATE_NEW_PROCESS_GROUP}
}
