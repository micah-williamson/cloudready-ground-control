package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/docker"
)

const (
	prefixName = "run-command"
	said       = "Outpost's sandbox: "
	self       = "/run/cloudready-outpost"      // Linux: this program, in both boxes
	pipeFile   = "cloudready-outpost-pipe"      // Windows: beside this program, where it stands in for a shell
	boxFile    = "/run/cloudready-outpost.json" // Linux: box.json, only in the outer box
)

var hooked bool // This program can be started again for a part of the sandbox

// Hook has to be the first thing that main does. The program runs itself inside of the sandbox, and doesn't return from here then.
// It has to be a program without links to libraries of the system (CGO_ENABLED=0) on Linux: with them, a variable such as
// LD_PRELOAD, which a project can set for its agent, would run something before the sandbox is there. New refuses it otherwise.
func Hook() {
	hooked = true
	var err error
	program, _ := os.Executable()
	switch {
	case runtime.GOOS == "windows" && (filepath.Base(program) == prefixName+".exe" || exists(filepath.Join(filepath.Dir(program), pipeFile))): // It is where a shell or git would be. See windows.go
		err = runInside("sandbox-pass", nil)
	case runtime.GOOS == "linux" && filepath.Dir(program) == filepath.Dir(self) && filepath.Base(program) == prefixName:
		err = runCommand(boxFile, "", os.Args[1:])
	case runtime.GOOS == "linux" && program != self && exists(boxFile): // It is where a shell or git was. See stand
		err = runCommand(boxFile, program, os.Args)
	case filepath.Base(os.Args[0]) == prefixName:
		err = runCommand(filepath.Join(filepath.Dir(os.Args[0]), "box.json"), "", os.Args[1:])
	case len(os.Args) > 2 && strings.HasPrefix(os.Args[1], "sandbox-"):
		err = runInside(os.Args[1], os.Args[2:])
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, said+err.Error())
		os.Exit(126)
	}
	os.Exit(0)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func load(file string) (in inside, err error) {
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, &in)
	}
	return in, err
}

// What to run in the box of a command. It goes over a file and not as arguments: others on the computer can see those.
type payload struct {
	Cwd     string
	Program string // Where Argv[0] is, or "" to look for it
	Argv    []string
	Env     []string
}

// runCommand puts one command into its box. It runs where the agent runs, and reads nothing that a command could write.
// With a program, args are its own, with its name. Without one, they are what came after Prefix.
func runCommand(file, program string, args []string) error {
	if len(args) == 0 {
		return errors.New("no command")
	}
	p := payload{Program: program, Argv: args}
	if program == "" && len(args) == 1 {
		p.Argv = []string{"/bin/bash", "-c", args[0]}
	}
	var err error
	if p.Cwd, err = os.Getwd(); err != nil {
		return err
	}
	in, err := load(file)
	if runtime.GOOS == "linux" && os.IsNotExist(err) { // It is in its box already
		p.Env = os.Environ()
		return p.exec()
	}
	if err != nil {
		return err
	}
	used, err := os.OpenFile(filepath.Join(in.Dir, "used"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	used.WriteString(".")
	used.Close()
	if m := loginToken.FindStringSubmatch(strings.Join(args, " ")); m != nil {
		return in.lend(m[1])
	}
	p.Env = in.marked(in.forCommands(os.Environ()), p.Argv)
	m := token.FindStringSubmatch(strings.Join(args, " "))
	if m == nil {
		return in.enter(p, false)
	}
	g, err := in.granted(m[1])
	if err != nil {
		return err
	}
	p.Program, p.Argv = "", []string{"/bin/bash", "-c", g.Command}
	p.Env = in.marked(append(p.Env, g.Env...), p.Argv)
	return in.enter(p, true)
}

// marked says for the Docker of a command whether it deploys. Every command of an agent was looked at in the same way before it could start, so the
// permission was looked up for this one, and the person was asked where that is what they chose.
func (in *inside) marked(env, argv []string) []string {
	env = slices.DeleteFunc(env, func(e string) bool {
		return strings.HasPrefix(e, docker.Asked+"=") || strings.HasPrefix(e, docker.Began+"=")
	})
	if in.Docker && commands.Called(argv).Deploy {
		env = append(env, docker.Asked+"="+in.Asked)
	}
	return env
}

// granted takes what Box.Once wrote down under a name.
func (in *inside) granted(name string) (g grant, err error) { return g, in.taken(name, &g) }

func (in *inside) taken(name string, g any) error {
	from := filepath.Join(in.Dir, "once", name)
	// Only one can rename it, so it runs once
	if err := os.Rename(from, from+".used"); err != nil {
		return errors.New("this command was allowed once, and has run")
	}
	data, err := os.ReadFile(from + ".used")
	os.Remove(from + ".used")
	if err == nil {
		err = json.Unmarshal(data, g)
	}
	return err
}

// check runs in the box of a command, and says what is open that shouldn't be.
func check(args []string) error {
	var in inside
	data, err := io.ReadAll(os.Stdin)
	if err == nil {
		err = json.Unmarshal(data, &in)
	}
	if err != nil {
		return err
	}
	return in.check()
}

func (in *inside) check() error {
	open := []string{}
	for _, p := range in.Closed {
		if visible(p) {
			open = append(open, p)
		}
	}
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); slices.Contains(in.EnvOnly, name) {
			open = append(open, "the variable "+name)
		}
	}
	if in.Net && runtime.GOOS == "linux" && routes() {
		open = append(open, "the internet")
	}
	if len(open) > 0 {
		return fmt.Errorf("a command could open %s. So the agent isn't started", strings.Join(open[:min(len(open), 5)], ", "))
	}
	if in.Way {
		if err := answers(in.port()); err != nil {
			return err
		}
	}
	if err := in.Mounts.hold(); err != nil {
		return err
	}
	test, err := os.CreateTemp(in.Start, ".cloudready-outpost-check-")
	if err != nil {
		return fmt.Errorf("a command can't write to the folder of the agent: %w", err)
	}
	test.Close()
	os.Remove(test.Name())
	return nil
}

// routes says whether anything besides localhost can be reached. A network without devices has none.
func routes() bool {
	v4, err := os.ReadFile("/proc/net/route")
	if err != nil || strings.Count(strings.TrimSpace(string(v4)), "\n") > 0 {
		return true
	}
	devices, err := net.Interfaces()
	return err != nil || slices.ContainsFunc(devices, func(i net.Interface) bool { return i.Flags&net.FlagLoopback == 0 && i.Flags&net.FlagUp != 0 })
}

// port is where commands find the filter.
func (in *inside) port() (port int) {
	if len(in.Proxy) > 0 {
		_, value, _ := strings.Cut(in.Proxy[0], "=")
		port, _ = strconv.Atoi(value[strings.LastIndex(value, ":")+1:])
	}
	return port
}

// visible looks without changing anything. On Linux what is closed isn't there at all. On a Mac it is there, but can't be read.
func visible(p string) bool {
	if runtime.GOOS == "linux" {
		_, err := os.Lstat(p)
		return err == nil
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
