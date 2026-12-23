//go:build !windows

package repositories

import (
	"os"
	"syscall"
)

func open(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func own(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// closed says that its names can be read, but not what is in it, or the other way round.
func closed(info os.FileInfo) bool {
	return os.Getuid() != 0 && own(info) && info.Mode()&0o500 != 0o500
}
