//go:build darwin

package browser

import (
	"context"
	"encoding/json/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Experimental.
//
// The sandbox of a window, made with Seatbelt. What is different from Linux:
//
//   - A browser can't put its pages in its own sandbox when it is in another one, so that is off. A page that breaks out of the browser is only held by
//     this one.
//   - The network can't be separated. The gate is a port of this computer, which other programs can use too. So it never leads to the internet.
//
// Before the browser starts, the part in the sandbox looks for a way out. When it finds one, there is no window.

// Supported says whether a window can have a sandbox on this system.
const Supported = true

const sandboxExec = "/usr/bin/sandbox-exec"

func start(ctx context.Context, c Config, s Server, port int) (_ window, err error) {
	program := c.Program
	if program == "" {
		if program, err = find("darwin", exists); err != nil {
			return nil, err
		}
	}
	dir, err := filepath.EvalSymlinks(c.Dir)
	if err != nil {
		return nil, err
	}
	helper := c.Helper
	if helper == "" {
		if helper, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	if helper, err = filepath.EvalSymlinks(helper); err != nil {
		return nil, err
	}
	person, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	w := &guarded{done: make(chan struct{})}
	defer func() {
		if err != nil {
			w.close()
		}
	}()
	w.gate = newGate(c, s)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	w.closing = append(w.closing, func() { l.Close() })
	go w.gate.http.Serve(l)
	// Something that answers, and that the part in the sandbox must not reach
	other, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	w.closing = append(w.closing, func() { other.Close() })

	gate := l.Addr().(*net.TCPAddr).Port
	in := filepath.Join(dir, "in")
	for _, d := range []string{in, filepath.Join(in, "tmp")} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return nil, err
		}
	}
	app := program
	if i := strings.Index(program, ".app/"); i > 0 {
		app = program[:i+len(".app")]
	}
	env := []string{"HOME=" + in, "TMPDIR=" + filepath.Join(in, "tmp") + "/", "PATH=/usr/bin:/bin"}
	for _, name := range []string{"LANG", "USER", "LOGNAME"} {
		env = append(env, name+"="+os.Getenv(name))
	}
	p := plan{Program: program, Env: env, Port: gate, Refused: []string{other.Addr().String()}, Closed: append([]string{person}, c.Closed...),
		Arguments: append(arguments(filepath.Join(in, "profile"), gate), "--no-sandbox", "--test-type")}
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	rules := filepath.Join(dir, "window.sb")
	for name, content := range map[string][]byte{filepath.Join(in, "plan"): data, rules: []byte(profile(in, app, helper, append([]string{person}, c.Closed...), gate))} {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(sandboxExec, "-f", rules, "--", helper, word, filepath.Join(in, "plan"))
	cmd.Env, cmd.Dir = env, in
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := w.run(ctx, cmd); err != nil {
		return nil, err
	}
	if err := w.opened(port); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *guarded) kill() { syscall.Kill(-w.cmd.Process.Pid, syscall.SIGKILL) }

func network() error { return nil } // it is looked at with plan.Refused

func visible(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	return true
}
