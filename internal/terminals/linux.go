//go:build linux

package terminals

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// errCantHold is for a kernel before 5.3. Without a pidfd, a signal could reach another process that just got the same number.
var errCantHold = errors.New("this kernel can't hold on to a process")

func processes() ([]process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var all []process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if p, err := stat(pid); err == nil {
			all = append(all, p)
		}
	}
	return all, nil
}

func stat(pid int) (process, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return process{}, errGone
	}
	// "12 (name) S 7 …", and a name can have anything in it. The state is field 3, the parent 4 and the start 22
	fields := bytes.Fields(data[bytes.LastIndexByte(data, ')')+1:])
	if len(fields) < 20 || fields[0][0] == 'Z' || fields[0][0] == 'X' {
		return process{}, errGone
	}
	parent, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return process{}, err
	}
	started, err := strconv.ParseUint(string(fields[19]), 10, 64)
	return process{identity{pid, started}, parent}, err
}

// opened is a process that can't be taken for another one: the pidfd stays with it, whatever its number is used for later.
type opened struct {
	pid, fd int
}

func open(id identity) (*opened, error) {
	if id.pid <= 1 {
		return nil, errGone
	}
	fd, err := unix.PidfdOpen(id.pid, 0)
	if errors.Is(err, unix.ESRCH) {
		return nil, errGone
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCantHold, err)
	}
	o := &opened{id.pid, fd}
	if now, err := stat(id.pid); err != nil || now.identity != id {
		o.close()
		return nil, errGone
	}
	info, err := os.Stat(o.path(""))
	if err != nil {
		o.close()
		return nil, errGone
	}
	if of, ok := info.Sys().(*syscall.Stat_t); !ok || int(of.Uid) != user() {
		o.close()
		return nil, errors.New("it belongs to another user")
	}
	return o, nil
}

// user is a variable for the tests, which can't be somebody else.
var user = os.Getuid

func (o *opened) path(name string) string { return fmt.Sprintf("/proc/%d/%s", o.pid, name) }

func (o *opened) close() { unix.Close(o.fd) }

func (o *opened) program() (string, error) {
	path, err := os.Readlink(o.path("exe"))
	return strings.TrimSuffix(path, " (deleted)"), err // the file of an older version can be gone while it runs
}

func (o *opened) arguments() ([]string, error) {
	data, err := os.ReadFile(o.path("cmdline"))
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"), nil
}

func (o *opened) folder(context.Context) (string, error) { return os.Readlink(o.path("cwd")) }

// there says whether it still runs. Then all that was read until now is of this process, because its number was never free.
func (o *opened) there() bool { return !o.over(0) }

func (o *opened) end() error {
	err := unix.PidfdSendSignal(o.fd, unix.SIGTERM, nil, 0)
	if errors.Is(err, unix.ESRCH) {
		return errGone
	}
	return err
}

func (o *opened) ended(ctx context.Context, most time.Duration) bool {
	for end := time.Now().Add(most); time.Now().Before(end) && ctx.Err() == nil; {
		if o.over(50 * time.Millisecond) {
			return true
		}
	}
	return o.over(0)
}

// over waits for the end, for this long.
func (o *opened) over(most time.Duration) bool {
	fds := []unix.PollFd{{Fd: int32(o.fd), Events: unix.POLLIN}}
	n, _ := unix.Poll(fds, int(most.Milliseconds()))
	return n > 0
}
