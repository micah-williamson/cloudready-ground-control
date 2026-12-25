//go:build linux

package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// idle is how long it stays without anything to do. It takes about 300 MB of memory, and is back in half a second.
	idle    = 15 * time.Minute
	named   = "docker" // for gVisor
	data    = "/var/lib/docker"
	starts  = 40 * time.Second
	unready = "it didn't start in time"
)

// daemon is the one of Docker in gVisor.
type daemon struct {
	in       Inside
	programs string
	saved    string // where the images of the product are
	state    string // of gVisor
	bundle   string // what gVisor starts
	raw      string // the socket of the daemon
	client   *http.Client
	cmd      *exec.Cmd
	ended    chan struct{}
}

// serve is the process that stays: it starts the daemon, passes on what commands want from it, and saves the images. It ends with the sandbox.
func serve() error {
	in, err := inside()
	if err != nil {
		return err
	}
	unix.CloseOnExec(3) // The lock. It is free again when this ends
	if err := os.MkdirAll(private, 0o700); err != nil {
		return err
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", private, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "mode=700"); err != nil {
		return err
	}
	d := &daemon{in: in, programs: filepath.Join(Programs, usual().name()), saved: filepath.Join(Images, usual().name()), raw: filepath.Join(private, "share", "docker.sock"),
		state: filepath.Join(state(), "gvisor"), bundle: filepath.Join(state(), "bundle")}
	d.client = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return d.dial(ctx) }}}
	// One that was killed can have left something
	d.gvisor("delete", "--force", named).Run()
	for _, p := range []string{socket(), d.state, d.bundle, filepath.Join(state(), "store")} {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	from := []string{""}
	// Nobody uses them now, so this is when they can go. Those of a command with a login are what the agent made
	if n := size(d.saved); n > 0 && !(in.Keep && n > kept/4*3) {
		from = append(from, d.saved)
	}
	if size(rest()) > 0 {
		from = append(from, rest())
	}
	for i := len(from) - 1; i >= 0; i-- {
		if err = d.start(from[i]); err == nil {
			if from[i] == d.saved { // The containers of the agent before
				d.ask("/containers/prune")
			}
			break
		}
		d.end()
		if i > 0 {
			fmt.Println("The saved images can't be used, so it starts without them:", err)
		}
	}
	if err != nil {
		return err
	}
	if err := os.RemoveAll(rest()); err != nil {
		return err
	}
	g := newGate(in, d.dial)
	l, err := net.Listen("unix", socket())
	if err != nil {
		return err
	}
	go g.serve(l)
	d.keep(g)
	l.Close()
	os.Remove(socket())
	d.end()
	return nil
}

func (d *daemon) dial(ctx context.Context) (net.Conn, error) {
	return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", d.raw)
}

func (d *daemon) gvisor(args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(d.programs, "runsc"), slices.Concat([]string{"--root=" + d.state, "--rootless", "--ignore-cgroups", "--network=host",
		"--host-uds=create", "--host-settings=ignore"}, args)...)
	cmd.Stdout, cmd.Stderr, cmd.Dir = os.Stdout, os.Stderr, "/"
	return cmd
}

// start returns when the daemon answers. With from, it has the images that were saved there.
func (d *daemon) start(from string) error {
	unix.Unmount(filepath.Join(d.state, "null-netns"), unix.MNT_DETACH) // of a start before, which gVisor leaves
	for _, p := range []string{d.state, filepath.Join(state(), "store"), filepath.Dir(d.raw)} {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
	}
	if err := d.write(); err != nil {
		return err
	}
	args := []string{"run", "-bundle", d.bundle}
	if from != "" {
		args = append(args, "-fs-restore-image-path", from)
	}
	d.cmd, d.ended = d.gvisor(append(args, named)...), make(chan struct{})
	d.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := d.cmd.Start(); err != nil {
		return err
	}
	go func(cmd *exec.Cmd, ended chan struct{}) {
		cmd.Wait()
		close(ended)
	}(d.cmd, d.ended)
	for end := time.Now().Add(starts); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		select {
		case <-d.ended:
			return errors.New("it ended while it started")
		default:
		}
		if answer, err := d.client.Get("http://docker/_ping"); err == nil {
			answer.Body.Close()
			if answer.StatusCode == http.StatusOK {
				return nil
			}
		}
	}
	return errors.New(unready)
}

func (d *daemon) end() {
	d.gvisor("delete", "--force", named).Run()
	if d.cmd != nil && d.cmd.Process != nil {
		d.cmd.Process.Kill()
		<-d.ended
	}
}

// ask wants something of the daemon that has no answer to wait for besides its end.
func (d *daemon) ask(path string) error {
	answer, err := d.client.Post("http://docker"+path, "application/json", nil)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	io.Copy(io.Discard, answer.Body)
	if answer.StatusCode >= 300 {
		return errors.New(answer.Status)
	}
	return nil
}

// running says whether there is a container that runs.
func (d *daemon) running() bool {
	answer, err := d.client.Get("http://docker/containers/json")
	if err != nil {
		return false
	}
	defer answer.Body.Close()
	var list []json.RawMessage
	return json.NewDecoder(answer.Body).Decode(&list) == nil && len(list) > 0
}

// keep returns when the daemon ended, or when nobody needs it any more.
func (d *daemon) keep(g *gate) {
	var saved, next time.Time
	for {
		select {
		case <-d.ended:
			return
		case <-time.After(500 * time.Millisecond):
		}
		g.state.Lock()
		changed, used := g.changed, g.used
		g.state.Unlock()
		if d.in.Keep && changed.After(saved) && time.Since(changed) > time.Second && time.Now().After(next) {
			if g.mu.TryLock() { // Otherwise something still runs, such as a build
				began := time.Now()
				if err := d.save(); err != nil {
					fmt.Println("The images weren't saved:", err)
				}
				g.mu.Unlock()
				saved, next = began, time.Now().Add(5*time.Since(began)) // so that it is never what takes most of the time
			}
			continue
		}
		if time.Since(used) > idle && !d.running() && g.mu.TryLock() {
			// The next command goes on with all that is there, also with what is too much to be saved for others
			err := d.checkpoint(rest())
			if err == nil && g.waiting(0) == 0 {
				return // and nobody comes in any more
			}
			if err != nil {
				fmt.Println("It stays, because what is in it can't be saved:", err)
			}
			os.RemoveAll(rest())
			g.state.Lock()
			g.used = time.Now()
			g.state.Unlock()
			g.mu.Unlock()
		}
	}
}

// save writes down the images and what builds need to go on faster, for the next agent of the product. It never deletes an image or a container, because
// the agent works with them.
func (d *daemon) save() error {
	if store() > kept {
		if err := d.ask("/build/prune?all=true"); err != nil {
			return err
		}
		if n := store(); n > kept {
			return fmt.Errorf("they take %d MB, and %d can be kept for the next agent", n>>20, int64(kept)>>20)
		}
	}
	work, err := os.MkdirTemp(Images, ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	fresh := filepath.Join(work, "images")
	if err := d.checkpoint(fresh); err != nil {
		return err
	}
	// Those of an agent that saved at the same time go
	if err := os.Rename(d.saved, filepath.Join(work, "before")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(fresh, d.saved)
}

// checkpoint writes all that Docker has into a new folder.
func (d *daemon) checkpoint(to string) error {
	if err := os.Mkdir(to, 0o700); err != nil {
		return err
	}
	said := &bytes.Buffer{}
	cmd := d.gvisor("fscheckpoint", "-leave-running", "-path", data, "-image-path", to, named)
	cmd.Stdout, cmd.Stderr = said, said
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(said.Bytes()))
	}
	return nil
}

// rest is where it has everything while it isn't there because nobody used it.
func rest() string { return filepath.Join(state(), "rest") }

// store is how much the images of this agent take on the disk now.
func store() (sum int64) {
	files, _ := filepath.Glob(filepath.Join(state(), "store", ".gvisor.filestore.*"))
	for _, f := range files {
		var info unix.Stat_t
		if unix.Stat(f, &info) == nil {
			sum += info.Blocks * 512
		}
	}
	return sum
}

// space is how much they can take: a part of what is free, when that is little.
func space() int64 {
	var disk unix.Statfs_t
	if unix.Statfs(state(), &disk) != nil {
		return room
	}
	return max(1<<30, min(room, int64(disk.Bavail)*disk.Bsize/2))
}

func full() bool { return store() > space()/10*9 }

// write makes what gVisor starts: a system with nothing in it but the programs of Docker, and the folder of the agent.
func (d *daemon) write() error {
	root := filepath.Join(d.bundle, "root")
	resolv, _ := os.ReadFile("/etc/resolv.conf")
	settings, err := json.Marshal(map[string]any{"builder": map[string]any{"gc": map[string]any{"enabled": true, "defaultKeepStorage": "8GB"}}})
	if err != nil {
		return err
	}
	for name, content := range map[string][]byte{"etc/passwd": []byte("root:x:0:0:root:/root:/bin/sh\n"), "etc/group": []byte("root:x:0:\n"), "etc/hosts": []byte("127.0.0.1 localhost\n"),
		"etc/resolv.conf": resolv, "etc/ssl/certs/ca-certificates.crt": certificates(), "etc/docker/daemon.json": settings} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(root, name), content, 0o644); err != nil {
			return err
		}
	}
	type mount struct {
		To      string   `json:"destination"`
		Kind    string   `json:"type"`
		From    string   `json:"source"`
		Options []string `json:"options,omitempty"`
	}
	images := filepath.Join(state(), "store")
	mounts := []mount{{"/proc", "proc", "proc", nil}, {"/dev", "tmpfs", "tmpfs", nil}, {"/sys", "sysfs", "sysfs", nil}, {"/sys/fs/cgroup", "cgroup", "cgroup", nil},
		{"/run", "tmpfs", "tmpfs", nil}, {data, "bind", images, []string{"rbind", "rw"}}, {"/programs", "bind", Programs, []string{"rbind", "ro"}},
		{Folder, "bind", Folder, []string{"rbind", "ro"}},
		{"/share", "bind", filepath.Dir(d.raw), []string{"rbind", "rw"}}, {"/tmp", "bind", "/tmp", []string{"rbind", "rw"}}}
	if !strings.HasPrefix(d.in.Folder, "/tmp/") {
		mounts = append(mounts, mount{d.in.Folder, "bind", d.in.Folder, []string{"rbind", "rw"}})
	}
	for _, m := range mounts {
		if err := os.MkdirAll(filepath.Join(root, m.To), 0o755); err != nil {
			return err
		}
	}
	rights := []string{}
	for _, r := range strings.Fields("CHOWN DAC_OVERRIDE DAC_READ_SEARCH FOWNER FSETID KILL SETGID SETUID SETPCAP LINUX_IMMUTABLE NET_BIND_SERVICE NET_BROADCAST NET_ADMIN NET_RAW IPC_LOCK " +
		"IPC_OWNER SYS_CHROOT SYS_PTRACE SYS_PACCT SYS_ADMIN SYS_NICE SYS_RESOURCE SYS_TTY_CONFIG MKNOD LEASE AUDIT_WRITE AUDIT_CONTROL SETFCAP") {
		rights = append(rights, "CAP_"+r)
	}
	has := map[string][]string{}
	for _, kind := range []string{"bounding", "effective", "inheritable", "permitted"} {
		has[kind] = rights
	}
	in := "/programs/" + usual().name()
	const hint = "dev.gvisor.spec.mount.images."
	spec := map[string]any{
		"ociVersion": "1.0.0", "hostname": named,
		"process": map[string]any{
			"user": map[string]any{"uid": 0, "gid": 0}, "cwd": "/", "capabilities": has,
			"rlimits": []any{map[string]any{"type": "RLIMIT_NOFILE", "hard": 65536, "soft": 65536}},
			"env":     append(proxy(), "PATH="+in+":/programs/"+others().name(), "HOME=/root"),
			"args": []string{Command, asInit, in + "/dockerd", "--host=unix:///share/docker.sock", "--group=root", "--data-root=" + data, "--exec-root=/run/docker", "--pidfile=/run/docker.pid",
				// Containers have the network of the sandbox, see running. gVisor can't make others here
				"--bridge=none", "--iptables=false", "--ip6tables=false", "--userland-proxy=false", "--storage-driver=overlay2"},
		},
		"root": map[string]any{"path": "root"}, "mounts": mounts,
		"linux": map[string]any{"namespaces": []any{map[string]any{"type": "pid"}, map[string]any{"type": "ipc"}, map[string]any{"type": "uts"}, map[string]any{"type": "mount"}}},
		// The images are in one file on the disk that gVisor alone reads, with owners and rights that the sandbox has no users for
		"annotations": map[string]string{hint + "type": "tmpfs", hint + "share": "container", hint + "source": images, hint + "options": fmt.Sprintf("rw,size=%d", space())},
	}
	config, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(d.bundle, "config.json"), config, 0o600)
}

// begin is the first program in gVisor, and becomes the daemon. Containers of the agent before can be among the saved images, and the daemon would start
// those that are to run always, also beside a command that got a login.
func begin(containers string, daemon []string) error {
	files, err := filepath.Glob(filepath.Join(containers, "*", "hostconfig.json"))
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := never(f); err != nil { // then the daemon doesn't know the container
			if err := os.RemoveAll(filepath.Dir(f)); err != nil {
				return err
			}
		}
	}
	return unix.Exec(daemon[0], daemon, os.Environ())
}

// never writes into the settings of a container that it isn't started again.
func never(file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	settings := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &settings); err != nil {
		return err
	}
	for name := range settings { // Docker reads names without looking at the case
		if strings.EqualFold(name, "RestartPolicy") {
			delete(settings, name)
		}
	}
	if data, err = json.Marshal(settings); err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}

// certificates are those that the computer trusts. Each distribution has them elsewhere.
func certificates() []byte {
	for _, p := range []string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/ca-bundle.pem", "/etc/ssl/cert.pem"} {
		if data, err := os.ReadFile(p); err == nil {
			return data
		}
	}
	return nil
}
