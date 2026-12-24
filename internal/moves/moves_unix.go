//go:build !windows

package moves

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func hide(*exec.Cmd) {}

// identity tells a folder apart from others on the same disk, also after it was moved. The number of a disk can be another one after a restart, so it isn't
// in it.
func identity(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.ErrUnsupported
	}
	return fmt.Sprint(st.Ino), nil
}

// disk is the one that a folder is on.
func disk(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.ErrUnsupported
	}
	return fmt.Sprint(st.Dev), nil
}

// rename moves a folder, and never replaces anything, also not an empty folder.
func rename(from, to string) error {
	err := renameNew(from, to)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) { // a disk that can't promise that
		if _, there := os.Lstat(to); !errors.Is(there, fs.ErrNotExist) {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
		}
		return os.Rename(from, to)
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// settle makes sure that what was renamed or made in a folder is still so after a power cut.
func settle(folder string) {
	if d, err := os.Open(folder); err == nil {
		d.Sync()
		d.Close()
	}
}
