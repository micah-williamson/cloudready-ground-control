//go:build !windows

package claude

import "syscall"

const nonblock = syscall.O_NONBLOCK
