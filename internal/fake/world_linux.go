//go:build linux

package fake

import (
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Tests that start a browser run in a world of their own, because their pages try to get out, and one of the browsers has no sandbox. It is a
// sandbox with another home folder, another session bus, no network of this computer and no screen but the hidden one. Programs that open links are replaced
// by one that writes down what it was asked for.

const worldName = "world-of-the-tests"

// InWorld says whether this is that world. It looks at the name of the computer, which can't be set by accident.
func InWorld() bool { name, _ := os.Hostname(); return name == worldName }

func homeOf() string {
	if home := os.Getenv("GROUND_CONTROL_TEST_WORLD_HOME"); home != "" {
		return home
	}
	return os.Getenv("HOME")
}

const (
	openedFile = "opened"  // in the home folder: links that were given to other programs
	busFile    = "bus.log" // what happens on the session bus
)

// Programs that open links.
var openers = []string{"xdg-open", "xdg-email", "gio", "gvfs-open", "exo-open", "kde-open", "kde-open5", "gnome-open", "x-www-browser", "sensible-browser", "thunderbird", "firefox"}

// makeWorld is a script and not bwrap, because that forbids new privileges for good, and then pasta can't start a sandbox. Whatever fails ends it.
const makeWorld = `
hostname "$W_NAME"
newline='
'
IFS=$newline
# Makes a place for a folder or a file. The third says what it is, when the first is covered
like() { if [ -d "${3:-$1}" ]; then mkdir -p "$2"; else mkdir -p "$(dirname "$2")"; [ -e "$2" ] || : > "$2"; fi; }
# The folders to keep are put aside, then the others are covered, then they come back
mount -t tmpfs none /mnt
n=0
for p in $W_KEEP; do n=$((n+1)); like "$p" /mnt/$n; mount --bind "$p" /mnt/$n; done
mkdir /mnt/opener.d; cp "$W_OPENER" /mnt/opener.d/opener
for p in $W_OPENERS; do mount --bind /mnt/opener.d/opener "$p"; done
mount -t tmpfs none /tmp
mount -t tmpfs none /run
mount -t tmpfs none /dev/shm
mount -t tmpfs none "$W_HOME"
chmod 1777 /tmp /dev/shm
mkdir -m 1777 /tmp/.X11-unix
mkdir -p "$W_RUN"
chmod 700 "$W_RUN"
n=0
for p in $W_KEEP; do n=$((n+1)); like "$p" "$p" /mnt/$n; mount --bind /mnt/$n "$p"; done
mount -o remount,bind,ro /
# An address that isn't localhost, for a server that a window must not reach. The other device leads nowhere: pasta wants one with a route
ip link set lo up
ip address add 192.0.2.1/24 dev lo
ip link add nowhere type veth peer name nobody
ip address add 198.51.100.2/24 dev nowhere
ip link set nobody up
ip link set nowhere up
ip route add default via 198.51.100.1
cd "$W_HERE"
u=$1 g=$2; shift 2
# Only the variables for this world
for v in $(env | sed -n 's/^V_//p'); do set -- "$@" "$v"; done
count=$(env | grep -c '^V_')
# They stand behind the arguments, and have to come first
total=$#; i=0
while [ $i -lt $((total-count)) ]; do set -- "$@" "$1"; shift; i=$((i+1)); done
# A browser doesn't start as root. The shell stays, to clean up after programs that lost their parent
code=0
unshare --user --mount --map-user="$u" --map-group="$g" env -i "$@" || code=$?
exit $code
`

// Possible says whether such a world can be made. AppArmor of Ubuntu doesn't let unshare mount anything, unless there is a profile for it.
func Possible() bool {
	return exec.Command("unshare", "--user", "--map-root-user", "--mount", "mount", "-t", "tmpfs", "none", "/mnt").Run() == nil &&
		exec.Command("bwrap", "--unshare-all", "--ro-bind", "/", "/", "true").Run() == nil
}

// World runs this program again in there, with these arguments. `dirs` are folders with what it needs besides the folder of its tests, and `env` has further
// variables. It gives the exit code.
func World(dirs []string, env map[string]string, arguments ...string) int {
	fail := func(err error) int { fmt.Fprintln(os.Stderr, "the world of the tests:", err); return 1 }
	stands, err := os.MkdirTemp("", "gc-world-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(stands)
	if err := os.WriteFile(filepath.Join(stands, "opener"), []byte("#!/bin/sh\necho \"$0 $*\" >> \""+homeOf()+"/"+openedFile+"\"\n"), 0o755); err != nil {
		return fail(err)
	}
	here, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	program, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	home := homeOf()
	run := fmt.Sprintf("/run/user/%d", os.Getuid())
	keep := append([]string{here, stands, filepath.Dir(program)}, dirs...) // what is there of the folders that are empty otherwise
	path := "/usr/local/bin:/usr/bin:/bin"
	if tools := os.Getenv("GROUND_CONTROL_TEST_TOOLS"); tools != "" {
		path = tools + ":" + path
		keep = append(keep, tools)
		links, _ := filepath.Glob(tools + "/*")
		for _, link := range links { // a tool can be a link to where it was unpacked
			if to, err := filepath.EvalSymlinks(link); err == nil && to != link {
				keep = append(keep, filepath.Dir(to))
			}
		}
	}
	if x, err := exec.LookPath("Xvfb"); err == nil && !strings.HasPrefix(x, "/usr/") {
		path = filepath.Dir(x) + ":" + path
		keep = append(keep, filepath.Dir(x))
	}
	screen := os.Getenv("GROUND_CONTROL_TEST_SCREEN")
	for _, e := range strings.Fields(screen) {
		if socket, ok := strings.CutPrefix(e, "WAYLAND_DISPLAY="); ok {
			keep = append(keep, socket)
		}
	}
	var covered []string
	for _, name := range openers {
		if p, err := filepath.EvalSymlinks("/usr/bin/" + name); err == nil {
			covered = append(covered, p)
		}
	}
	vars := map[string]string{"PATH": path, "HOME": home, "XDG_RUNTIME_DIR": run, "DBUS_SESSION_BUS_ADDRESS": "unix:path=" + run + "/bus", "LANG": "C.UTF-8",
		"GROUND_CONTROL_TEST_WORLD_HOME": home, // a test can have another HOME
		"GROUND_CONTROL_TEST_SCREEN":     screen, "GROUND_CONTROL_TEST_REQUIRE": os.Getenv("GROUND_CONTROL_TEST_REQUIRE")}
	maps.Copy(vars, env)
	world := exec.Command("unshare", append([]string{"--user", "--map-root-user", "--mount", "--net", "--ipc", "--uts", "--pid", "--fork", "--kill-child", "--mount-proc",
		"sh", "-euc", makeWorld, "sh", fmt.Sprint(os.Getuid()), fmt.Sprint(os.Getgid()), program}, arguments...)...)
	world.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "W_NAME=" + worldName, "W_HOME=" + home, "W_RUN=" + run, "W_HERE=" + here, "W_OPENER=" + filepath.Join(stands, "opener"),
		"W_KEEP=" + strings.Join(keep, "\n"), "W_OPENERS=" + strings.Join(covered, "\n")}
	for name, value := range vars {
		world.Env = append(world.Env, "V_"+name+"="+value)
	}
	world.Stdout, world.Stderr = os.Stdout, os.Stderr
	world.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := world.Run(); err != nil {
		return 1
	}
	return 0
}

// Live has all of that there while run does, and is called in the world.
func Live(run func() int) int {
	fail := func(what string, err error) int {
		fmt.Fprintln(os.Stderr, "the world of the tests:", what, err)
		return 1
	}
	socket := os.Getenv("XDG_RUNTIME_DIR") + "/bus"
	bus := exec.Command("dbus-daemon", "--session", "--nofork", "--nopidfile", "--address=unix:path="+socket)
	if err := bus.Start(); err != nil {
		return fail("the session bus", err)
	}
	defer bus.Process.Kill()
	for range 200 {
		if c, err := net.Dial("unix", socket); err == nil {
			c.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	log, err := os.Create(filepath.Join(homeOf(), busFile))
	if err != nil {
		return fail("", err)
	}
	watch := exec.Command("dbus-monitor", "--session")
	watch.Stdout, watch.Stderr = log, log
	if err := watch.Start(); err != nil {
		return fail("the watcher of the bus", err)
	}
	defer watch.Process.Kill()
	portal, err := dbus.Connect("unix:path=" + socket)
	if err != nil {
		return fail("the portal", err)
	}
	defer portal.Close()
	if err := portal.Export(openPortal{}, "/org/freedesktop/portal/desktop", "org.freedesktop.portal.OpenURI"); err != nil {
		return fail("the portal", err)
	}
	if _, err := portal.RequestName("org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue); err != nil {
		return fail("the portal", err)
	}
	return run()
}

// openPortal stands in for the part of the desktop portal that opens links.
type openPortal struct{}

func (openPortal) OpenURI(_, address string, _ map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f, err := os.OpenFile(filepath.Join(homeOf(), openedFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "/", dbus.MakeFailedError(err)
	}
	defer f.Close()
	fmt.Fprintln(f, "portal", address)
	return "/", nil
}

// Desktop gives what reached the desktop of this world until now.
func Desktop(t *testing.T) (opened, bus string) {
	t.Helper()
	a, _ := os.ReadFile(filepath.Join(homeOf(), openedFile))
	b, err := os.ReadFile(filepath.Join(homeOf(), busFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(a), string(b)
}
