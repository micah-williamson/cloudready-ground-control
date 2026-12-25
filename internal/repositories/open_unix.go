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

// Mine says whether something belongs to the person who runs this, and not to another user of the computer.
func Mine(path string) bool {
	info, err := os.Stat(path)
	return err == nil && own(info)
}

// closed says that its names can be read, but not what is in it, or the other way round.
func closed(info os.FileInfo) bool {
	return os.Getuid() != 0 && own(info) && info.Mode()&0o500 != 0o500
}
