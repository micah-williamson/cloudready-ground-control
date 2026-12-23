//go:build !windows

package remote

import "syscall"

const nonblock = syscall.O_NONBLOCK
