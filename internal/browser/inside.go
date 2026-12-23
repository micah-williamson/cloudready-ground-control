//go:build linux || darwin

package browser

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// plan is what the part in the sandbox has to do. It has no secret in it.
type plan struct {
	Program   string
	Arguments []string
	Env       []string
	Closed    []string // what must not be there
	Refused   []string // addresses that must not answer
	Gate      string   // the socket of the gate, or "" when it is on the port already
	Port      int      // where the browser finds it
}

const word = "guarded-browser"

// What the part in the sandbox has open.
const (
	fromUs = 3 + iota // the DevTools of the browser, in both directions
	toUs
	life  // closes when Ground Control is gone
	state // for "ok", or what is wrong
)

// Hook has to be at the start of main. In the sandbox of a window, this program checks it and starts the browser, and doesn't return from here then.
func Hook() {
	if len(os.Args) != 3 || os.Args[1] != word {
		return
	}
	told := os.NewFile(state, "state")
	if err := inside(os.Args[2], told); err != nil {
		fmt.Fprint(told, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func inside(file string, told *os.File) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var p plan
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	if err := p.check(); err != nil {
		return fmt.Errorf("the sandbox of the window doesn't hold, so it isn't opened: %w", err)
	}
	if p.Gate != "" {
		l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p.Port))
		if err != nil {
			return err
		}
		go forward(l, p.Gate)
	}
	if err := p.answers(); err != nil {
		return err
	}
	for fd := range state + 1 {
		if fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
	runtime.LockOSThread()
	browser := exec.Command(p.Program, p.Arguments...)
	browser.Env, browser.Stderr = p.Env, os.Stderr
	browser.ExtraFiles = []*os.File{os.NewFile(fromUs, "from"), os.NewFile(toUs, "to")}
	if err := browser.Start(); err != nil {
		return err
	}
	for _, f := range browser.ExtraFiles {
		f.Close() // so that they close with the browser
	}
	told.WriteString("ok")
	told.Close()
	signal.Ignore(syscall.SIGINT)
	go func() {
		io.Copy(io.Discard, os.NewFile(life, "life"))
		browser.Process.Kill()
		os.Exit(0)
	}()
	browser.Wait()
	return nil
}

// forward gives what comes to the port to the gate.
func forward(l net.Listener, gate string) {
	for {
		here, err := l.Accept()
		if err != nil {
			time.Sleep(50 * time.Millisecond) // such as too many files
			continue
		}
		go func() {
			defer here.Close()
			there, err := net.Dial("unix", gate)
			if err != nil {
				return
			}
			defer there.Close()
			join(here, here, there)
		}()
	}
}

// check looks for a way out, and for files of the person.
func (p plan) check() error {
	for _, c := range p.Closed {
		if visible(c) {
			return fmt.Errorf("%s is open", c)
		}
	}
	if err := network(); err != nil {
		return err
	}
	for _, address := range p.Refused {
		c, err := net.DialTimeout("tcp", address, 2*time.Second)
		if err == nil {
			c.Close()
			return errors.New("other servers can be reached")
		}
	}
	return nil
}

// answers asks the gate for a website that doesn't exist. It has to be the gate that says no.
func (p plan) answers() error {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", p.Port), 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(c, "GET / HTTP/1.0\r\n\r\n")
	head := make([]byte, 12)
	if _, err := io.ReadFull(c, head); err != nil || !strings.HasSuffix(string(head), fmt.Sprint(http.StatusBadRequest)) {
		return fmt.Errorf("the gate of the window doesn't answer: %q", head)
	}
	return nil
}
