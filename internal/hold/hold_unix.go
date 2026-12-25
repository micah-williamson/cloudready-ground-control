//go:build !windows

package hold

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// Hook has to be at the start of main. The program is the one in between when it was started as such, and doesn't return then.
func Hook() {
	if len(os.Args) > 2 && os.Args[1] == word {
		os.Exit(between(os.Args[2:]))
	}
}

// Around gives the arguments that start an agent with this program (self) in between.
func Around(self string, argv []string) []string { return append([]string{self, word}, argv...) }

// Held is one agent. While this end of the pipe is open, it may run.
type Held struct{ other, own *os.File }

// Prepare has to come before the start.
func Prepare(cmd *exec.Cmd) (*Held, error) {
	other, own, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{other} // is number 3 there
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true // so that a Ctrl+C in a terminal is only for Outpost
	return &Held{other, own}, nil
}

func (h *Held) Started(*exec.Cmd) error { return h.other.Close() }

func (h *Held) End() {
	h.other.Close()
	h.own.Close()
}

func between(argv []string) int {
	pipe := os.NewFile(3, "outpost")
	syscall.CloseOnExec(3)
	adopt()
	child := make(chan os.Signal, 1)
	signal.Notify(child, syscall.SIGCHLD)
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT)
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGTERM)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "Outpost:", err)
		return 127
	}
	os.Stdin.Close()
	over := make(chan struct{})
	go func() {
		pipe.Read(make([]byte, 1)) // only returns when Outpost ended, or lets go
		close(over)
	}()
	code := -1
	for code < 0 {
		select {
		case <-over:
			code = 128 + int(syscall.SIGKILL)
		case <-asked:
			code = 128 + int(syscall.SIGTERM)
		case <-child:
			if status, ended := reap(cmd.Process.Pid); ended {
				if code = status.ExitStatus(); status.Signaled() {
					code = 128 + int(status.Signal())
				}
			}
		}
	}
	below := belowOf(cmd.Process.Pid)
	// A program can start another one while this looks, so it looks until nobody is left
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		all := below(os.Getpid())
		for _, pid := range all {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		reap(cmd.Process.Pid)
		if len(all) == 0 {
			break
		}
	}
	return code
}

// reap clears away what ended, and says whether the agent did.
func reap(agent int) (status syscall.WaitStatus, ended bool) {
	for {
		var s syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &s, syscall.WNOHANG, nil)
		if err == syscall.EINTR {
			continue
		}
		if pid <= 0 || err != nil {
			return status, ended
		}
		if pid == agent {
			status, ended = s, true
		}
	}
}

// tree gives all that come from a process, when parents has the parent of each.
func tree(root int, parents map[int]int) (all []int) {
	for pid := range parents {
		seen := 0
		for up := pid; up > 1 && seen < 1000; up = parents[up] {
			if up == root {
				if pid != root {
					all = append(all, pid)
				}
				break
			}
			seen++
		}
	}
	return all
}
