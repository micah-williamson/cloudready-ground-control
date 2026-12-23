//go:build darwin

package terminals

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// NOT TRIED on a Mac by hand.

var errCantHold = errors.New("a process can't be held on this system") // it never comes here

// zombie is SZOMB in sys/proc.h: it has ended, and its parent hasn't asked how yet.
const zombie = 5

func processes() ([]process, error) {
	list, err := unix.SysctlKinfoProcSlice("kern.proc.uid", user())
	if err != nil {
		return nil, err
	}
	var all []process
	for i := range list {
		if p := &list[i]; p.Proc.P_stat != zombie {
			all = append(all, known(p))
		}
	}
	return all, nil
}

func known(p *unix.KinfoProc) process {
	at := p.Proc.P_starttime
	return process{identity{int(p.Proc.P_pid), uint64(at.Sec)*1_000_000 + uint64(at.Usec)}, int(p.Eproc.Ppid)}
}

// opened is a process. The system has nothing that stays with it, so its start is compared each time that it counts. Between the last time and the signal
// there is a tiny gap.
type opened struct{ identity }

func open(id identity) (*opened, error) {
	if id.pid <= 1 {
		return nil, errGone
	}
	o := &opened{id}
	now, err := unix.SysctlKinfoProc("kern.proc.pid", id.pid)
	if err != nil || now.Proc.P_stat == zombie || known(now).identity != id {
		return nil, errGone
	}
	if int(now.Eproc.Ucred.Uid) != user() || int(now.Eproc.Pcred.P_ruid) != user() {
		return nil, errors.New("it belongs to another user")
	}
	return o, nil
}

// user is a variable for the tests, which can't be somebody else.
var user = os.Getuid

func (o *opened) close() {}

func (o *opened) program() (string, error) {
	data, err := unix.SysctlRaw("kern.procargs2", o.pid)
	if err != nil {
		return "", err
	}
	path, _, err := parameters(data)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("its path isn't known")
	}
	// It is the path that it was started with, which is mostly a link to the version of then
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return path, nil
}

func (o *opened) arguments() ([]string, error) {
	data, err := unix.SysctlRaw("kern.procargs2", o.pid)
	if err != nil {
		return nil, err
	}
	_, arguments, err := parameters(data)
	return arguments, err
}

func (o *opened) folder(ctx context.Context) (string, error) {
	ctx, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-a", "-n", "-P", "-w", "-p", strconv.Itoa(o.pid), "-d", "cwd", "-Fn")
	cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8") // otherwise it writes other letters as numbers
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return folderIn(string(out))
}

func (o *opened) there() bool {
	_, err := open(o.identity)
	return err == nil
}

func (o *opened) end() error {
	if !o.there() {
		return errGone
	}
	err := unix.Kill(o.pid, unix.SIGTERM)
	if errors.Is(err, unix.ESRCH) {
		return errGone
	}
	return err
}

func (o *opened) ended(ctx context.Context, most time.Duration) bool {
	for end := time.Now().Add(most); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
		if !o.there() {
			return true
		}
	}
	return !o.there()
}
