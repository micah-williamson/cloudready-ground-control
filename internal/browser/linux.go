//go:build linux

package browser

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// The sandbox of a window, made with bubblewrap. In it are the programs of the system, the browser and an empty home folder in memory. Its network has
// nothing but a localhost of its own, with the gate on a port. The browser puts its pages in its own sandbox, in this one.

const (
	self      = "/run/cloudready-outpost"
	planFile  = "/run/window.json"
	gateFile  = "/run/gate"
	home      = "/window"
	gatePort  = 48124
	homeBytes = 2 << 30 // the most that the profile can take of the memory
)

// Of /etc, only what programs need to show text and pages.
var etc = []string{"/etc/fonts", "/etc/ld.so.cache", "/etc/ld.so.conf", "/etc/ld.so.conf.d", "/etc/alternatives", "/etc/localtime", "/etc/ssl/certs", "/etc/pki/tls/certs",
	"/etc/pki/ca-trust/extracted", "/etc/ca-certificates/extracted", "/etc/vulkan"}

var policyFolders = []string{"/etc/opt/chrome/policies/managed", "/etc/chromium/policies/managed", "/etc/chromium-browser/policies/managed",
	"/etc/opt/edge/policies/managed", "/etc/brave/policies/managed"}

func start(ctx context.Context, c Config, s Server, port int) (_ window, err error) {
	program := c.Program
	if program == "" {
		if program, err = find("linux", exists); err != nil {
			return nil, err
		}
	}
	bwrap := ""
	for _, name := range []string{"bwrap", "/usr/bin/bwrap"} {
		if p, err := exec.LookPath(name); err == nil {
			bwrap = p
			break
		}
	}
	if bwrap == "" {
		return nil, Problem("bubblewrap is missing, which makes the sandbox of the window")
	}
	var env []string
	if c.Screen != nil {
		env = c.Screen()
	}
	w := &guarded{done: make(chan struct{})}
	defer func() {
		if err != nil {
			w.close()
		}
	}()
	args := []string{"--unshare-all", "--die-with-parent", "--new-session", "--hostname", "cloudready-outpost", "--proc", "/proc", "--dev", "/dev",
		"--tmpfs", "/tmp", "--tmpfs", "/run", "--size", fmt.Sprint(homeBytes), "--tmpfs", home}
	// Without the folders of programs: a link to another program, such as mailto, would start one
	for _, p := range []string{"/usr/lib", "/usr/lib32", "/usr/lib64", "/usr/libx32", "/usr/share"} {
		if exists(p) {
			args = append(args, "--ro-bind", p, p)
		}
	}
	inEnv := []string{"HOME=" + home, "PATH=/nowhere", "NO_AT_BRIDGE=1"}
	for _, e := range env {
		if name, _, _ := strings.Cut(e, "="); name == "LANG" || name == "LANGUAGE" || name == "TZ" || strings.HasPrefix(name, "LC_") {
			inEnv = append(inEnv, e)
		}
	}

	// The screen
	how := "x11"
	switch {
	case value(env, "WAYLAND_DISPLAY") != "":
		screen, err := newWayland(env)
		if err != nil {
			return nil, err
		}
		file, err := w.serve(c.Dir, "wayland", screen.connect)
		if err != nil {
			return nil, err
		}
		how = "wayland"
		args = append(args, "--perms", "0700", "--dir", "/run/screen", "--ro-bind", file, "/run/screen/wayland-0")
		inEnv = append(inEnv, "XDG_RUNTIME_DIR=/run/screen", "WAYLAND_DISPLAY=wayland-0")
	case value(env, "DISPLAY") != "":
		screen, err := newX(ctx, c.Dir, env)
		if err != nil {
			return nil, err
		}
		w.raise = screen.raise
		file, err := w.serve(c.Dir, "x", screen.connect)
		if err != nil {
			return nil, err
		}
		args = append(args, "--ro-bind", file, "/tmp/.X11-unix/X0")
		inEnv = append(inEnv, "DISPLAY=:0")
	default:
		return nil, Problem("there is no screen")
	}

	// The way out
	w.gate = newGate(c, s)
	l, err := sandbox.Listen(filepath.Join(c.Dir, "gate"))
	if err != nil {
		return nil, err
	}
	w.closing = append(w.closing, func() { l.Close() })
	go w.gate.http.Serve(l)

	for _, p := range []string{"/lib", "/lib32", "/lib64", "/libx32"} {
		if to, err := os.Readlink(p); err == nil {
			args = append(args, "--symlink", to, p)
		} else if exists(p) {
			args = append(args, "--ro-bind", p, p)
		}
	}
	for _, p := range etc {
		if exists(p) {
			args = append(args, "--ro-bind", p, p)
		}
	}
	real, err := filepath.EvalSymlinks(program)
	if err != nil {
		return nil, err
	}
	if folder := filepath.Dir(real); !strings.HasPrefix(folder, "/usr/") {
		args = append(args, "--ro-bind", folder, folder)
	}
	helper := c.Helper
	if helper == "" {
		if helper, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	person, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	closed := append([]string{person, c.Dir, fmt.Sprintf("/run/user/%d", os.Getuid()), "/run/dbus", "/run/systemd", "/run/docker.sock", "/run/cups", "/root", "/mnt", "/media",
		"/etc/machine-id", "/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local", "/usr/games"}, c.Closed...)
	p := plan{Program: real, Env: inEnv, Closed: closed, Gate: gateFile, Port: gatePort,
		Arguments: append(arguments(home+"/profile", gatePort), "--ozone-platform="+how, "--disable-gpu", "--enable-unsafe-swiftshader", "--class=cloudready-outpost-browser")}
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	account := fmt.Sprintf("guest:x:%d:%d::%s:/bin/false\n", os.Getuid(), os.Getgid(), home)
	for name, content := range map[string][]byte{"plan": data, "policy": policies(), "passwd": []byte(account), "group": fmt.Appendf(nil, "guest:x:%d:\n", os.Getgid())} {
		if err := os.WriteFile(filepath.Join(c.Dir, name), content, 0o600); err != nil {
			return nil, err
		}
	}
	in := func(name, to string) { args = append(args, "--ro-bind", filepath.Join(c.Dir, name), to) }
	in("plan", planFile)
	in("gate", gateFile)
	in("passwd", "/etc/passwd")
	in("group", "/etc/group")
	for _, f := range policyFolders {
		in("policy", f+"/cloudready-outpost.json")
	}
	args = append(args, "--ro-bind", helper, self, "--chdir", home, "--", self, word, planFile)

	cmd := exec.Command(bwrap, args...)
	cmd.Env, cmd.Dir = []string{"PATH=/usr/bin:/bin", "LANG=C"}, "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := w.run(ctx, cmd); err != nil {
		return nil, err
	}
	if err := w.opened(port); err != nil {
		return nil, err
	}
	if w.raise != nil {
		go func() { // once, when it appears: it isn't there yet
			for range 20 {
				if there, err := w.raise(false); there || err != nil {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
		}()
	}
	return w, nil
}

// serve answers on a socket in dir.
func (w *guarded) serve(dir, name string, connect func(net.Conn)) (file string, err error) {
	file = filepath.Join(dir, name)
	l, err := sandbox.Listen(file)
	if err != nil {
		return "", err
	}
	w.closing = append(w.closing, func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err == nil {
				go connect(c)
			}
		}
	}()
	return file, nil
}

// kill ends bwrap, and Linux ends all that is in its sandbox with it.
func (w *guarded) kill() { w.cmd.Process.Kill() }

// Supported says whether a window can have a sandbox on this system.
const Supported = true

// network says whether anything besides localhost can be reached.
func network() error {
	devices, err := net.Interfaces()
	if err != nil {
		return err
	}
	for _, i := range devices {
		if i.Flags&net.FlagLoopback == 0 {
			return errors.New("there is a network")
		}
	}
	v4, err := os.ReadFile("/proc/net/route")
	if err != nil || strings.Count(strings.TrimSpace(string(v4)), "\n") > 0 {
		return errors.New("there is a way to another network")
	}
	return nil
}

func visible(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
