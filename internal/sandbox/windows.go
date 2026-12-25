//go:build windows

package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/sandbox/psec"
)

// How it fits together:
//
//	sandbox-outer                  this program, outside of any box. It makes the boxes, and all of them end with it
//	  the box of the agent         the folder with the projects, programs, and what only the agent may have
//	    sandbox-stay               checks the box, and stays as its way to the filter, when there is one
//	    sandbox-agent, the agent
//	      bash, git, pwsh …        are this program for the agent (sandbox-pass): it asks sandbox-outer to start the real one
//	  the box of the commands      the same without what only the agent may have
//	    sandbox-stay               also brings the pages of the agent's servers out, for the browser of the person
//	    the commands
//	  a box for Box.Once           made when it is needed, with Config.Once open
//	  a box for Box.Lend           made for one command, with the login that it may read. It ends with the command, and all in it too
//
// A box can't make another one, so a command isn't started by the agent but by sandbox-outer, with the streams of the program that asked.
// All commands share one box, so a server goes on when its command has ended, and a later one can reach or stop it.

const pageAddress = "127.0.0.2" // A server of the agent has the same port on 127.0.0.1, and this is still only this computer

// plan is what sandbox-outer has to know, besides inside.
type plan struct {
	Agent, Commands, Once psec.Spec
	Lend                  psec.Spec         // Without a home folder and one for temporary files, which each such command has for itself
	Open                  []string          // For all commands, and shown in their home folders
	Held                  []string          // Folders that nobody may rename: something in them has to stay where it is
	Shells                map[string]string // Where the real ones are, by the name that the agent uses
	Home, HomeOnce, Temp  string
	Own, Way              string // Where the filters answer, outside of the boxes
	Ports                 []int
}

// Supported says whether this Windows has the sandbox: Windows 11 does from version 24H2 on, and Windows Server doesn't. It can still lack
// something: see Problems.
func Supported() bool {
	_, _, err := psec.Supported()
	return err == nil
}

func New(c Config) (Box, error) {
	if _, _, err := psec.Supported(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNone, err)
	}
	if c.Local != 0 {
		return nil, errors.New("the sandbox of Windows can't open a server of this computer to agents, such as a CloudReady that runs here. " +
			"With their internet on \"Only these websites\" or \"Never\", a filter leads them there")
	}
	for _, f := range []string{c.Folder} {
		for _, name := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "PUBLIC"} {
			if p := os.Getenv(name); p != "" && (within(f, p) || within(p, f)) {
				return nil, fmt.Errorf("%s is too much for an agent", f)
			}
		}
	}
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

func (b *box) Limits() Limits { return Limits{Address: pageAddress} }

func (b *box) shell(folder, name string) string {
	return filepath.Join(b.Dir, "shell", folder, name+".exe")
}

func (b *box) build() error {
	c := b.config
	p := plan{Home: filepath.Join(b.Dir, "home"), HomeOnce: filepath.Join(b.Dir, "home-once"), Temp: filepath.Join(b.Dir, "tmp"), Shells: shells()}
	b.inside.Prefix = b.shell("run", prefixName)
	for _, d := range []string{p.HomeOnce, filepath.Dir(b.shell("run", "")), filepath.Dir(b.shell("cmd", "")), filepath.Dir(b.shell("bin", "")), filepath.Dir(b.shell("box", ""))} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	// One copy, because a program that runs can't be deleted, also not under another name. The folders are like those of Git for
	// Windows, because agents look for bash beside git
	if err := duplicate(c.Helper, b.inside.Prefix); err != nil {
		return err
	}
	stand := []string{b.shell("box", "box"), b.shell("cmd", "cmd"), b.shell("cmd", "taskkill")}
	for name := range p.Shells {
		folder := "cmd"
		if name == "bash" || name == "sh" {
			folder = "bin"
		}
		stand = append(stand, b.shell(folder, name))
	}
	for _, s := range slices.Compact(slices.Sorted(slices.Values(stand))) {
		if err := os.Link(b.inside.Prefix, s); err != nil {
			return err
		}
	}

	// A rule is for a path, so it also counts for what isn't there yet, and for what replaces a file
	protected := []string{}
	opened := append([]string{c.Folder}, b.outside()...)
	hold := func(dir string) {
		in := top(opened, dir)
		p.Held = append(append(p.Held, in), above(dir, in)...)
	}
	spots, missing := b.closable()
	for _, s := range spots {
		hold(s.dir)
		for _, name := range s.names {
			protected = append(protected, filepath.Join(s.dir, name))
			if s.git && strings.HasPrefix(name, "config") {
				// git writes to this one and renames it. Who had it open would still have it open after that, as the real one
				protected = append(protected, filepath.Join(s.dir, name+".lock"))
			}
		}
	}
	for dir, files := range missing { // There is no rule for what is in a folder that isn't there
		hold(filepath.Dir(dir))
		b.risky = append(b.risky, files...)
	}
	slices.Sort(p.Held)
	p.Held = slices.Compact(p.Held)
	shared := psec.Spec{Read: slices.Concat(c.Programs, installed(slices.Concat(opened, []string{b.Home, b.Dir}, c.Closed)), c.Open.Read, protected, []string{b.shell("box", "box")}),
		Write: slices.Concat(opened, c.Open.Write, []string{p.Temp}), UI: noClipboard}
	for _, g := range []string{".gitconfig", ".config/git/config"} {
		if g, err := filepath.EvalSymlinks(filepath.Join(b.Home, g)); err == nil {
			shared.Read = append(shared.Read, g)
			b.env = append(b.env, "GIT_CONFIG_GLOBAL="+g)
			break
		}
	}
	online := func(s psec.Spec) psec.Spec {
		s.Capabilities, s.Internet = []string{"internetClient"}, true
		s.Blocked = []string{"169.254.0.0/16"} // Where computers in a cloud find their login
		return s
	}
	p.Commands, p.Agent = shared, shared
	if c.Internet == Allow {
		p.Commands = online(shared)
	}
	p.Once, p.Lend = p.Commands, p.Commands
	p.Lend.Write = slices.Concat(opened, c.Open.Write)
	p.Open = slices.Concat(c.Open.Read, c.Open.Write)
	p.Commands.Write = append(slices.Clone(shared.Write), p.Home)
	p.Once.Read = slices.Concat(shared.Read, c.Once.Read)
	p.Once.Write = slices.Concat(shared.Write, c.Once.Write, []string{p.HomeOnce})
	if c.Own == nil {
		p.Agent = online(shared)
	}
	p.Agent.Read = slices.Concat(shared.Read, c.AgentRead, []string{filepath.Join(b.Dir, "shell"), filepath.Join(b.Dir, "agent")})
	p.Agent.Write = slices.Concat(shared.Write, c.Agent)
	// The real ones are closed to the agent, so nothing depends on that it takes ours
	p.Agent.Deny = realShells(p.Shells)
	for home, open := range map[string][]string{p.Home: slices.Concat(c.Open.Read, c.Open.Write), p.HomeOnce: slices.Concat(c.Open.Read, c.Open.Write, c.Once.Read, c.Once.Write)} {
		if err := showInHome(b.Home, b.Dir, home, open); err != nil {
			return err
		}
	}

	for _, w := range []struct {
		way Way
		at  *string
	}{{c.Own, &p.Own}, {c.Way, &p.Way}} {
		if w.way != nil {
			l, err := newLocal()
			if err != nil {
				return err
			}
			b.open(w.way, l)
			*w.at = l.Addr().String()
		}
	}
	// The ports are open on this computer, which only Allow lets them be
	if c.Ports > 0 && c.Internet == Allow {
		var err error
		if b.ports, err = takePorts(c.Ports); err != nil {
			return err
		}
		p.Ports = b.ports
		b.env = append(b.env, fmt.Sprintf("OUTPOST_PORTS=%d-%d", b.ports[0], b.ports[len(b.ports)-1]))
	}
	for _, name := range systemNames {
		if v := os.Getenv(name); v != "" {
			b.env = append(b.env, name+"="+v)
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(b.Dir, "plan.json"), data, 0o600); err != nil {
		return err
	}
	return b.finish(slices.Concat(p.Once.Read, p.Once.Write, []string{p.Home}))
}

// systemNames are what programs of Windows can't do without.
var systemNames = []string{"SystemRoot", "SystemDrive", "windir", "ComSpec", "PATHEXT", "OS", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData", "CommonProgramFiles",
	"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "PROCESSOR_IDENTIFIER", "USERNAME", "COMPUTERNAME"}

// noClipboard also keeps programs from changing the settings of the screen, and from logging the person out.
const noClipboard = 0x2 | 0x4 | 0x8 | 0x10 | 0x80

func duplicate(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// shells finds the programs that commands are started with, by the names that an agent uses for them.
func shells() map[string]string {
	found := map[string]string{}
	add := func(name, p string) bool {
		p, err := filepath.EvalSymlinks(p)
		if err == nil {
			found[name] = p
		}
		return err == nil
	}
	if root := os.Getenv("SystemRoot"); root != "" {
		add("cmd", filepath.Join(root, `System32\cmd.exe`))
		add("powershell", filepath.Join(root, `System32\WindowsPowerShell\v1.0\powershell.exe`))
	}
	if p, err := exec.LookPath("pwsh"); err == nil {
		add("pwsh", p)
	}
	if p, err := exec.LookPath("git"); err == nil && add("git", p) {
		// Never the first bash in PATH: that is often the one of WSL
		if root := gitRoot(found["git"]); root != "" {
			add("bash", filepath.Join(root, `bin\bash.exe`))
			add("sh", filepath.Join(root, `bin\sh.exe`))
		}
	}
	return found
}

// realShells are the folders of all shells that an agent could find, not only of those that are used.
func realShells(used map[string]string) (dirs []string) {
	add := func(p string) {
		if p, err := filepath.EvalSymlinks(p); err == nil && !slices.Contains(dirs, p) {
			dirs = append(dirs, p)
		}
	}
	for name, p := range used {
		if root := gitRoot(p); root != "" {
			add(root)
		} else if name != "cmd" && name != "git" {
			add(filepath.Dir(p))
		} else if name == "git" {
			add(p)
		}
	}
	for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "LOCALAPPDATA"} {
		if p := os.Getenv(name); p != "" {
			add(filepath.Join(p, "Git"))
			add(filepath.Join(p, "Programs", "Git"))
			add(filepath.Join(p, "PowerShell"))
		}
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if root := gitRoot(filepath.Join(d, "x")); root != "" {
			add(root)
		}
		if exists(filepath.Join(d, "pwsh.exe")) && !within(os.Getenv("SystemRoot"), d) {
			add(filepath.Join(d, "pwsh.exe"))
		}
	}
	return dirs
}

// gitRoot is where Git for Windows is, for a program in it, or "".
func gitRoot(p string) string {
	for p = filepath.Dir(p); filepath.Dir(p) != p; p = filepath.Dir(p) {
		if exists(filepath.Join(p, `usr\bin`)) && exists(filepath.Join(p, "cmd")) {
			return p
		}
	}
	return ""
}

// installed lists the programs in PATH that are outside of the home folder and of Windows itself. Windows opens only some of them.
func installed(not []string) (found []string) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil || !filepath.IsAbs(dir) || within(dir, os.Getenv("SystemRoot")) {
			continue
		}
		if root := gitRoot(filepath.Join(dir, "x")); root != "" {
			dir = root
		} else {
			dir = installation(dir)
		}
		if filepath.Dir(dir) == dir || slices.Contains(found, dir) || slices.ContainsFunc(not, func(n string) bool { return within(n, dir) || within(dir, n) }) {
			continue
		}
		found = append(found, dir)
	}
	return found
}

// showInHome makes what is open in the home folder of the person (from) show up in that of the commands.
func showInHome(from, dir, home string, open []string) error {
	for _, p := range open {
		rel, err := filepath.Rel(from, p)
		if err != nil || !filepath.IsLocal(rel) || within(p, dir) {
			continue
		}
		link := filepath.Join(home, rel)
		if exists(link) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			return err
		}
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if !info.IsDir() { // A copy: in a link to a file, commands could write what they may only read
			if err := duplicate(p, link); err != nil {
				return err
			}
			continue
		}
		// Unlike other links, one of this kind needs no rights
		cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), `System32\cmd.exe`))
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `cmd.exe /d /v:off /s /c "mklink /J "` + link + `" "` + p + `""`}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("a link to %s can't be made: %s", p, bytes.TrimSpace(out))
		}
	}
	return nil
}

func (b *box) Agent(argv ...string) *exec.Cmd {
	cmd := exec.Command(b.config.Helper, slices.Concat([]string{"sandbox-outer", b.Dir}, argv)...)
	cmd.Dir = b.Dir
	cmd.Env = append(slices.Clone(b.env), b.config.AgentEnv...)
	const noWindow = 0x8000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
	return cmd
}

func (b *box) Start(cmd *exec.Cmd) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := filepath.Join(b.Dir, "state")
	os.Remove(state)
	os.Remove(filepath.Join(b.Dir, "used"))
	last := &tail{}
	if cmd.Stderr == nil {
		cmd.Stderr = last
	} else {
		cmd.Stderr = io.MultiWriter(cmd.Stderr, last)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	watch, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		kill(cmd)
		cmd.Wait()
		return err
	}
	defer syscall.CloseHandle(watch)
	for end := time.Now().Add(60 * time.Second); ; {
		if data, err := os.ReadFile(state); err == nil && string(data) == "ok" {
			b.started = append(b.started, cmd)
			return nil
		}
		ended, _ := syscall.WaitForSingleObject(watch, 10)
		if ended == syscall.WAIT_OBJECT_0 || time.Now().After(end) {
			if data, err := os.ReadFile(state); err == nil && string(data) == "ok" { // The agent was fast
				b.started = append(b.started, cmd)
				return nil
			}
			kill(cmd)
			cmd.Wait()
			return fmt.Errorf("the sandbox doesn't work, so the agent wasn't started: %s", strings.TrimSpace(last.String()))
		}
	}
}

// kill ends sandbox-outer. Windows ends all that is in its boxes then.
func kill(cmd *exec.Cmd) { cmd.Process.Kill() }

func runInside(mode string, args []string) error {
	switch mode {
	case "sandbox-outer":
		return outer(args[0], args[1:])
	case "sandbox-stay":
		return stay()
	case "sandbox-agent":
		return runAgent(args[0], args[1:])
	case "sandbox-pass":
		return pass()
	}
	return errors.New("unknown")
}

// Commands go over sandbox-pass here. See inside_windows.go
func (in *inside) enter(payload, bool) error { return ErrNone }
func (in *inside) lend(string) error         { return ErrNone }
func (p payload) exec() error                { return ErrNone }

type lender struct{}

func (*lender) end() {}

// keep writes down what was allowed, where only sandbox-outer reads it.
func (b *box) keep(name string, l lent) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b.Dir, "once", name), data, 0o600)
}

// Problems says what is missing for a sandbox. It tries one, because the number of a version says little about what works in it.
func Problems(ctx context.Context) []Problem {
	if _, _, err := psec.Supported(); err != nil {
		return []Problem{{What: "This Windows has no sandbox for agents. It needs Windows 11, version 24H2 or later, with the updates of October 2026 or later"}}
	}
	failed := func(err error) []Problem {
		return []Problem{{What: "The sandbox of Windows doesn't work: " + err.Error()}}
	}
	dir, err := os.MkdirTemp("", "cloudready-outpost-")
	if err != nil {
		return failed(err)
	}
	defer remove(dir)
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return failed(err)
	}
	e, err := psec.New(psec.Spec{Write: []string{dir}, Read: installed(nil)})
	if err != nil {
		return failed(err)
	}
	defer e.Close()
	stop := context.AfterFunc(ctx, e.End)
	defer stop()
	env := environment(dir)
	for _, name := range systemNames {
		env = append(env, name+"="+os.Getenv(name))
	}
	env = append(env, "USERPROFILE="+dir, "APPDATA="+dir, "LOCALAPPDATA="+dir, "TEMP="+dir, "TMP="+dir)
	if name, _ := usable(shells(), func(program, line string) error { return try(e, program, line, dir, env) }); name == "" {
		return []Problem{noShell}
	}
	return nil
}

var noShell = Problem{What: "No shell works in the sandbox of Windows. It needs PowerShell 7, or Git for Windows 2.98 or later", Fix: "winget install --id Microsoft.PowerShell"}

// usable finds the shell for the commands. Git Bash before 2.98 doesn't start in a sandbox, and PowerShell 5 starts without its commands.
func usable(shells map[string]string, try func(program, line string) error) (name string, broken []string) {
	for _, s := range [][2]string{{"bash", ` -c "echo x | cat"`}, {"pwsh", ` -NoProfile -NonInteractive -Command "Get-Location"`}} {
		p := shells[s[0]]
		if p == "" {
			continue
		}
		err := try(p, syscall.EscapeArg(p)+s[1])
		for range 2 { // See crash.go
			if err != nil {
				err = try(p, syscall.EscapeArg(p)+s[1])
			}
		}
		if err != nil {
			broken = append(broken, s[0])
		} else if name == "" {
			name = s[0]
		}
	}
	return name, broken
}

// try runs something short in a box.
func try(e *psec.Environment, program, line, dir string, env []string) error {
	null, err := os.OpenFile("NUL", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	h := syscall.Handle(null.Fd())
	process, _, err := e.Start(psec.Command{Program: program, Line: line, Dir: dir, Env: env, Streams: [3]syscall.Handle{h, h, h}})
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(process)
	if r, _ := syscall.WaitForSingleObject(process, 30_000); r != syscall.WAIT_OBJECT_0 {
		syscall.TerminateProcess(process, 1)
		return errors.New("no answer")
	}
	var code uint32
	if err := syscall.GetExitCodeProcess(process, &code); err != nil || code != 0 {
		return fmt.Errorf("it ended with %#x", code)
	}
	return nil
}
