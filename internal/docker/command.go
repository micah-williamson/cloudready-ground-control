//go:build linux

package docker

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	asDaemon = "outpost-docker-daemon"
	asForget = "outpost-docker-forget"
	asInit   = "outpost-docker-init" // in gVisor
)

// Hook has to be called right after sandbox.Hook: this program is also the command `docker` of an agent, and what starts its daemon. It doesn't
// return from here then, whatever name the command was called by.
func Hook() {
	program, _ := os.Executable()
	if program == Command && len(os.Args) > 2 && os.Args[1] == asInit {
		fmt.Fprintln(os.Stderr, begin(filepath.Join(data, "containers"), os.Args[2:]))
		os.Exit(1)
	}
	if _, err := os.Lstat(Settings); err != nil || program != Command && filepath.Base(program) != "docker" {
		return
	}
	var err error
	code := 0
	switch os.Args[0] {
	case asDaemon:
		err = serve()
	case asForget:
		err = forget(os.Args[1:])
	default:
		code, err = command(os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Outpost: "+err.Error())
		os.Exit(125) // as Docker does when it is the reason, and not what ran
	}
	os.Exit(code)
}

func inside() (in Inside, err error) {
	data, err := os.ReadFile(Settings)
	if err == nil {
		err = json.Unmarshal(data, &in)
	}
	return in, err
}

// proxy has the variables that lead to the filter for websites, when there is one. Docker takes them from its own settings otherwise.
func proxy() (env []string) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	return env
}

func command(args []string) (code int, err error) {
	in, err := inside()
	if err != nil {
		return 0, err
	}
	for _, name := range []string{"DOCKER_HOST", "DOCKER_CONTEXT", "BUILDX_BUILDER"} {
		if v := os.Getenv(name); v != "" && v != "default" && v != address() {
			return 0, refuse("%s leads to another Docker, and only the one of Outpost can be reached. Take the variable away.", name)
		}
	}
	p, err := look(args, in, proxy())
	if err != nil {
		return 0, err
	}
	if p.push {
		if err := in.pushes(os.Getenv(Asked)); err != nil {
			return 0, err
		}
	}
	if err := ready(usual(), wantUsual); err != nil {
		return 0, err
	}
	if p.others {
		if err := ready(others(), wantOthers); err != nil {
			return 0, err
		}
	}
	env, err := environment(p)
	if err != nil {
		return 0, err
	}
	if !p.words {
		if err := started(); err != nil {
			return 0, err
		}
	}
	if p.push && p.program != "docker" && !p.words {
		c, err := pushingBuild()
		if err != nil {
			return 0, err
		}
		defer c.Close()
	}
	cmd := exec.Command(filepath.Join(Programs, usual().name(), p.program), p.args...)
	cmd.Args[0], cmd.Env = strings.TrimSuffix(p.program, "-buildx"), env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	// Ctrl+C goes to all that is in the terminal. Others only come to this one
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go func() {
		for s := range signals {
			cmd.Process.Signal(s)
		}
	}()
	cmd.Wait()
	status := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if code = status.ExitStatus(); status.Signaled() {
		code = 128 + int(status.Signal())
	}
	if code != 0 && !p.words && full() {
		fmt.Fprintf(os.Stderr, "Outpost: the images of an agent can take %d GB here, and that is full. `docker system prune -af` makes room.\n", space()>>30)
	}
	if code != 0 && p.push && !in.Keep {
		fmt.Fprintln(os.Stderr, "Outpost: when it says that the image isn't there: a command with a login has a Docker of its own, with the images as they were a while ago. Build it in the same command.")
	}
	return code, nil
}

// pushes says why an image can't be pushed. It is the same question as for every other deploy, and that one comes before a command starts.
func (in Inside) pushes(asked string) error {
	if in.may(asked) {
		return nil
	}
	if in.Push == AskedFirst {
		return refuse("nobody was asked about this push, because it wasn't written in the command itself. Run it as a command such as `docker push registry/name:tag`, with that name and not from a script. The question comes before it starts then.")
	}
	return refuse("deploying and publishing isn't allowed on this computer, so nothing can be pushed. Don't look for another way. Say in the chat what you couldn't do.")
}

// pushingBuild lets a build push until that is closed.
func pushingBuild() (io.Closer, error) {
	c, err := net.Dial("unix", socket())
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: docker\r\nContent-Length: 0\r\n%s: %s\r\n\r\n", mayPush, header, os.Getenv(Asked))
	c.SetReadDeadline(time.Now().Add(20 * time.Second))
	answer, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err == nil && answer.StatusCode != http.StatusOK {
		err = errors.New(answer.Status)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// ready has Outpost fetch programs when they aren't there.
func ready(s set, want string) error {
	there := func() bool {
		_, err := os.Stat(filepath.Join(Programs, s.name()))
		return err == nil
	}
	if there() {
		return nil
	}
	c, err := net.Dial("unix", Fetch)
	if err != nil {
		return fmt.Errorf("%s isn't there, and Outpost doesn't answer: %w", s.about, err)
	}
	defer c.Close()
	fmt.Fprintln(c, want)
	for lines := bufio.NewScanner(c); lines.Scan(); {
		line := lines.Text()
		if why, failed := strings.CutPrefix(line, "-"); failed {
			return fmt.Errorf("%s couldn't be downloaded: %s", s.about, why)
		}
		if line == "ok" && there() {
			return nil
		}
		fmt.Fprintln(os.Stderr, strings.TrimSpace(line))
	}
	return fmt.Errorf("%s couldn't be downloaded", s.about)
}

// environment is that of the command, with the Docker and the folder for logins that count here.
func environment(p plan) (env []string, err error) {
	home, _ := os.UserHomeDir()
	config := p.config
	if config == "" {
		config = os.Getenv("DOCKER_CONFIG") // A program such as CDK has one of its own, and deletes it
	}
	if config == "" {
		config = filepath.Join(home, ".docker")
		if own, err := ownLogins(p.login, config); err != nil {
			return nil, err
		} else if own != "" {
			config = own
		}
	}
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		if !slices.Contains([]string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_TLS", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "DOCKER_CUSTOM_HEADERS", "BUILDX_BUILDER", "BUILDX_CONFIG"}, name) {
			env = append(env, e)
		}
	}
	if asked := os.Getenv(Asked); asked != "" {
		env = append(env, "DOCKER_CUSTOM_HEADERS="+header+"="+asked)
	}
	return append(env, "DOCKER_HOST="+address(), "DOCKER_CONFIG="+config, "BUILDX_CONFIG="+filepath.Join(state(), "buildx"), "DOCKER_CLI_HINTS=false"), nil
}

// ownLogins is the folder for the logins of the whole command that this one is a part of, or "" when it has none. A new one begins with what the
// person opened, and is gone when the command is.
func ownLogins(login bool, opened string) (string, error) {
	began := os.Getenv(Began)
	pid, err := strconv.Atoi(began)
	folder := filepath.Join(logins, strconv.Itoa(pid))
	if _, there := os.Stat(folder); err == nil && there == nil {
		return folder, nil
	}
	if !login {
		return "", nil
	}
	if err != nil {
		return "", errors.New("a login only counts for the command that it is in, and it isn't known which one this is")
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return "", errors.New("a login only counts for the command that it is in, and that one has ended")
	}
	process := os.NewFile(uintptr(fd), "command")
	defer process.Close()
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	if data, err := os.ReadFile(filepath.Join(opened, "config.json")); err == nil {
		if err := os.WriteFile(filepath.Join(folder, "config.json"), data, 0o600); err != nil {
			return "", err
		}
	}
	watch := exec.Command(Command, folder)
	watch.Args[0], watch.ExtraFiles, watch.Dir = asForget, []*os.File{process}, "/"
	watch.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := watch.Start(); err != nil {
		os.RemoveAll(folder)
		return "", err
	}
	return folder, nil
}

// forget deletes the logins of a command when it has ended.
func forget(args []string) error {
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	poll := []unix.PollFd{{Fd: 3, Events: unix.POLLIN}}
	for {
		if n, err := unix.Poll(poll, -1); n > 0 || err != nil && err != unix.EINTR {
			break
		}
	}
	if len(args) != 1 || filepath.Dir(args[0]) != logins {
		return errors.New("unknown")
	}
	return os.RemoveAll(args[0])
}

// state is where the daemon of this agent has its files. They go with the agent.
func state() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".outpost-docker")
}

func socket() string  { return filepath.Join(state(), "docker.sock") }
func address() string { return "unix://" + socket() }

func answers() bool {
	c, err := net.DialTimeout("unix", socket(), 5*time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// started returns when the daemon answers. The first command starts it, and it stays for the others.
func started() error {
	if err := os.MkdirAll(state(), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(state(), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	var ended chan struct{}
	for end := time.Now().Add(2 * time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if answers() {
			return nil
		}
		if ended != nil {
			select {
			case <-ended:
				return errors.New(why())
			default:
				continue
			}
		}
		// Whoever has the lock starts it, or is it
		if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
			continue
		}
		log, err := os.Create(filepath.Join(state(), "log"))
		if err != nil {
			return err
		}
		defer log.Close()
		daemon := exec.Command(Command)
		daemon.Args[0], daemon.Dir, daemon.Stdout, daemon.Stderr, daemon.ExtraFiles = asDaemon, "/", log, log, []*os.File{lock}
		daemon.Env = append(proxy(), "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "HOME="+os.Getenv("HOME"))
		// A place for its files that other commands don't see
		daemon.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}, GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}}
		if err := daemon.Start(); err != nil {
			return err
		}
		ended = make(chan struct{})
		go func() {
			daemon.Wait()
			close(ended)
		}()
	}
	return errors.New(why())
}

// why is the end of what the daemon said.
func why() string {
	data, _ := os.ReadFile(filepath.Join(state(), "log"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return "Docker didn't start. When this comes again, it can't run on this computer, and what needs it has to go another way, such as over GitHub. It says: " + strings.Join(lines[max(0, len(lines)-3):], "\n")
}
