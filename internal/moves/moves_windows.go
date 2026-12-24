package moves

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func hide(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

func about(path string) (info windows.ByHandleFileInformation, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return info, err
	}
	const all = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(name, 0, all, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return info, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer windows.CloseHandle(h)
	return info, windows.GetFileInformationByHandle(h, &info)
}

// identity tells a folder apart from others on the same disk, also after it was moved.
func identity(path string) (string, error) {
	info, err := about(path)
	return fmt.Sprint(uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)), err
}

// disk is the one that a folder is on.
func disk(path string) (string, error) {
	info, err := about(path)
	return fmt.Sprint(info.VolumeSerialNumber), err
}

// rename moves a folder, and never replaces anything or copies to another disk. Windows refuses it while a program has a file open there or works in it. A
// virus scanner only has it for a moment, so this tries for a while.
func rename(from, to string) error {
	old, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	fresh, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	for tries := 0; ; tries++ {
		err = windows.MoveFileEx(old, fresh, windows.MOVEFILE_WRITE_THROUGH)
		open := errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
		if open && tries < 20 {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		switch {
		case open:
			return &InTheWay{[]string{fmt.Sprintf("A program has a file open in %s, or works in it. Close it there first.", show(from))}}
		case err != nil:
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
		}
		return nil
	}
}

func settle(string) {}

// programs can't be seen here. Windows refuses to move a folder with an open file in it, and then all of it goes back.
func programs(context.Context) ([]use, error) { return nil, nil }

func mounts() []string { return nil }
