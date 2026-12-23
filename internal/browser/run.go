//go:build linux || darwin

package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// guarded is a window with a browser in a sandbox.
type guarded struct {
	*pages
	gate    *gate
	cmd     *exec.Cmd
	closing []func()
	raise   func(use bool) (there bool, err error) // brings the window to the front, where the browser can't
	done    chan struct{}                          // the window is gone
	once    sync.Once
	last    bytes.Buffer  // what the browser said first
	ended   chan struct{} // the sandbox is gone, with all that was in it
}

// starter starts programs from one thread that stays: Pdeathsig counts for a thread, and Go ends those.
var starter = sync.OnceValue(func() chan func() {
	c := make(chan func())
	go func() {
		runtime.LockOSThread()
		for f := range c {
			f()
		}
	}()
	return c
})

// run starts the sandbox, and waits until the part in it has checked everything and started the browser.
func (w *guarded) run(ctx context.Context, cmd *exec.Cmd) error {
	var files []*os.File
	pipe := func() (r, wr *os.File, err error) {
		if r, wr, err = os.Pipe(); err == nil {
			files = append(files, r, wr)
		}
		return r, wr, err
	}
	fail := func(err error) error {
		for _, f := range files {
			f.Close()
		}
		return err
	}
	toIt, us, err := pipe()
	if err != nil {
		return fail(err)
	}
	ours, fromIt, err := pipe()
	if err != nil {
		return fail(err)
	}
	alive, hold, err := pipe()
	if err != nil {
		return fail(err)
	}
	said, saying, err := pipe()
	if err != nil {
		return fail(err)
	}
	cmd.ExtraFiles = []*os.File{toIt, fromIt, alive, saying}
	cmd.Stderr = &first{to: &w.last}
	cmd.WaitDelay = 2 * time.Second
	result := make(chan error)
	starter() <- func() { result <- cmd.Start() }
	if err := <-result; err != nil {
		return fail(err)
	}
	for _, f := range cmd.ExtraFiles {
		f.Close()
	}
	w.cmd, w.ended = cmd, make(chan struct{})
	w.closing = append(w.closing, func() { hold.Close(); us.Close(); ours.Close() })
	go func() {
		defer close(w.ended)
		cmd.Wait()
		w.once.Do(func() { close(w.done) })
	}()
	defer said.Close()
	limit, _ := ctx.Deadline()
	said.SetReadDeadline(limit)
	defer context.AfterFunc(ctx, func() { said.SetReadDeadline(time.Now()) })()
	answer, err := io.ReadAll(io.LimitReader(said, 2000))
	if string(answer) != "ok" {
		if len(answer) > 0 {
			return errors.New(string(answer))
		}
		w.kill()
		<-w.ended
		if p := unboxed(w.last.String()); p != "" {
			return p
		}
		return fmt.Errorf("the sandbox of the window doesn't work: %s (%v)", strings.TrimSpace(w.last.String()), err)
	}
	w.pages = newPages(us, ours)
	go func() {
		select {
		case <-w.pages.empty: // the person closed the last one
		case <-w.pages.over:
		case <-w.done:
			return
		}
		w.kill()
	}()
	return nil
}

// opened is for the first page. When that fails, what the browser said is worth more: it doesn't start without a sandbox of its own, for example.
func (w *guarded) opened(port int) error {
	err := w.open(port)
	if err == nil {
		return nil
	}
	w.kill()
	<-w.ended
	if p := unboxed(w.last.String()); p != "" {
		return p
	}
	return fmt.Errorf("%w. The browser said: %q", err, strings.TrimSpace(w.last.String()))
}

// unboxed finds out from what was said whether the system doesn't let bwrap or the browser make a sandbox. The browser ends by itself then.
func unboxed(said string) Problem {
	const status = ". \"ground-control status\" says what is missing"
	switch {
	case strings.HasPrefix(said, "bwrap: "):
		said, _, _ = strings.Cut(said, "\n")
		return Problem("the system doesn't let Ground Control make the sandbox of the window (" + said + ")" + status)
	case strings.Contains(said, "No usable sandbox"), strings.Contains(said, "run without sandboxing"):
		return Problem("the system doesn't let the browser make its own sandbox, and without that no window opens" + status)
	}
	return ""
}

// first keeps the beginning of what a program says.
type first struct{ to *bytes.Buffer }

func (f *first) Write(p []byte) (int, error) {
	f.to.Write(p[:min(len(p), max(0, 2000-f.to.Len()))])
	return len(p), nil
}

func (w *guarded) front() error {
	err := w.pages.front()
	if err == nil && w.raise != nil {
		_, err = w.raise(true)
	}
	return err
}

func (w *guarded) gone() <-chan struct{} { return w.done }

// close ends the browser, and only returns when nothing of it is left. It can be called more than once.
func (w *guarded) close() {
	if w.cmd != nil {
		select {
		case <-w.ended:
		default:
			w.kill()
			<-w.ended
		}
	}
	for _, f := range w.closing {
		f()
	}
	if w.gate != nil {
		w.gate.close()
	}
}
