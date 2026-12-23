//go:build darwin

package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
)

// A sandbox of Seatbelt probably can't be started in another one. So only the commands are in it, each in one with the same
// profile, and the agent itself isn't: that hides its login from its commands, which matters more. The caller has to keep the
// file tools of the agent in the folder by other means.

const sandboxExec = "/usr/bin/sandbox-exec"

func New(c Config) (Box, error) {
	b, err := newBox(c)
	if err != nil {
		return nil, err
	}
	if err := b.build(); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func (b *box) Limits() Limits {
	return Limits{AgentOutside: true, ServersOpen: true, ServersShared: true}
}

func (b *box) build() error {
	c := b.config
	// The network of a Mac can't be separated, so a filter is a port there. That of the agent is closed to its commands
	at := func(w Way) (int, error) {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		b.open(w, l)
		return l.Addr().(*net.TCPAddr).Port, nil
	}
	denied := 0
	if c.Own != nil {
		port, err := at(c.Own)
		if err != nil {
			return err
		}
		denied = port
		b.env = append(b.env, proxy(port, "")...)
	}
	if c.Way != nil {
		port, err := at(c.Way)
		if err != nil {
			return err
		}
		b.Proxy = proxy(port, ownServers)
	}
	if err := os.Symlink(c.Helper, b.inside.Prefix); err != nil {
		return err
	}
	protected, err := b.protected()
	if err != nil {
		return err
	}
	home, tmp := filepath.Join(b.Dir, "home"), filepath.Join(b.Dir, "tmp")
	s := seatbelt{denied: denied, internet: c.Internet == Allow, protected: protected, write: slices.Concat(c.Folders, []string{home, tmp}, c.Open.Write),
		read: slices.Concat(c.Programs, c.Open.Read, []string{c.Helper})}
	for _, p := range []string{".gitconfig", ".config/git/config", ".config/git/ignore"} {
		if p, err := filepath.EvalSymlinks(filepath.Join(b.Home, p)); err == nil {
			s.read = append(s.read, p)
		}
	}
	for _, f := range c.Folders {
		if git, _ := gitDir(f); git != "" {
			s.frozen = append(s.frozen, git)
			if !within(git, f) {
				s.write = append(s.write, git)
			}
		}
		for _, p := range protected {
			s.frozen = append(s.frozen, above(p, f)...)
		}
	}
	for _, p := range b.risky {
		if filepath.Base(p) == ".git" {
			continue // A new product needs "git init". Appeared lists it
		}
		s.absent = append(s.absent, p)
		// Or commands could fill a folder elsewhere and rename it to this
		for d := filepath.Dir(p); !exists(d); d = filepath.Dir(d) {
			s.above = append(s.above, d)
		}
	}
	// Commands have a home folder of their own, because they can't write to the real one. What is open is there as a link
	for _, p := range slices.Concat(s.read, s.write, c.Once.Read, c.Once.Write) {
		for _, at := range append([]string{p}, b.links[p]...) {
			if rel, err := filepath.Rel(b.Home, at); err == nil && filepath.IsLocal(rel) && !within(p, b.Dir) {
				link := filepath.Join(home, rel)
				if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
					return err
				}
				if err := os.Symlink(p, link); err != nil && !os.IsExist(err) {
					return err
				}
			}
		}
	}
	once := s
	once.read = slices.Concat(s.read, c.Once.Read)
	once.write = slices.Concat(s.write, c.Once.Write)
	b.Profile, b.ProfOnce = filepath.Join(b.Dir, "commands.sb"), filepath.Join(b.Dir, "once.sb")
	for file, profile := range map[string]seatbelt{b.Profile: s, b.ProfOnce: once} {
		if err := os.WriteFile(file, []byte(profile.String()), 0o600); err != nil {
			return err
		}
	}
	if c.Ports > 0 && c.Internet == Allow {
		if b.ports, err = takePorts(c.Ports); err != nil {
			return err
		}
		b.env = append(b.env, fmt.Sprintf("GROUND_CONTROL_PORTS=%d-%d", b.ports[0], b.ports[len(b.ports)-1]))
	}
	b.Closed = append(b.Closed, filepath.Join(b.Home, "Library/Keychains"), "/private/var/run/docker.sock")
	opened := slices.Concat(once.read, once.write)
	for _, at := range b.links {
		opened = append(opened, at...)
	}
	return b.finish(opened)
}

func (b *box) Agent(argv ...string) *exec.Cmd {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = b.Folders[0]
	cmd.Env = append(slices.Clone(b.env), b.config.AgentEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// Start can't make the system end the agent with Ground Control, as on Linux. The caller has to call Close, also after a crash.
func (b *box) Start(cmd *exec.Cmd) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, err := json.Marshal(b.inside)
	if err != nil {
		return err
	}
	probe := exec.Command(b.inside.Prefix, b.config.Helper, "sandbox-check", "-")
	probe.Dir, probe.Env, probe.Stdin = cmd.Dir, cmd.Env, bytes.NewReader(data)
	if out, err := probe.CombinedOutput(); err != nil {
		return fmt.Errorf("the sandbox doesn't work, so the agent wasn't started: %s (%w)", bytes.TrimSpace(out), err)
	}
	os.Remove(filepath.Join(b.Dir, "used"))
	if err := cmd.Start(); err != nil {
		return err
	}
	b.started = append(b.started, cmd)
	return nil
}

func kill(cmd *exec.Cmd) { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

func runInside(mode string, args []string) error {
	if mode == "sandbox-check" {
		return check(args)
	}
	return errors.New("unknown")
}

func (in *inside) enter(p payload, once bool) error {
	profile := in.Profile
	if once {
		profile = in.ProfOnce
	}
	home, tmp := filepath.Join(in.Dir, "home"), filepath.Join(in.Dir, "tmp")
	env := append(p.Env, "HOME="+home, "TMPDIR="+tmp+"/")
	return syscall.Exec(sandboxExec, slices.Concat([]string{sandboxExec, "-f", profile, "--"}, p.Argv), env)
}

func Problems(context.Context) []Problem {
	if _, err := os.Stat(sandboxExec); err != nil {
		return []Problem{{What: "sandbox-exec is missing, which is part of macOS"}}
	}
	return nil
}

func (p payload) exec() error { return ErrNone } // Only for Linux
