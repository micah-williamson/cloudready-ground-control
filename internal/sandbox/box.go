package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// What the part inside has to know. It is in Dir, where commands can't read it.
type inside struct {
	Dir, Home, Prefix  string
	Net                bool     // Commands have a network of their own without internet
	Way, Own           bool     // There is a filter for commands, and for the agent itself
	Proxy              []string // NAME=value, for commands only, in place of what the agent has
	EnvOnly, EnvPass   []string // Names that commands never get, and names that they get although they look like a login
	Outer, Inner, Once []string // Linux: arguments for bwrap, for the agent, its commands, and a command of Box.Once
	Profile, ProfOnce  string   // macOS: files with the profile for sandbox-exec
	Closed             []string // Checked at each start
	Settings           []string // Of Outpost. Checked for the agent too
	Folder, Start      string
	Mounts             mounts   // Linux: what sandbox-net does before the boxes are made
	Unreachable        []string // Linux: addresses of this computer
	Bwrap, Nsenter, IP string
	Lend               string // Linux and macOS: the socket for commands of Box.Lend
	Docker             bool   // Linux: commands have a Docker
	Asked              string // What docker.Asked is for a command that deploys, so that its Docker knows that the permission for that was looked up
}

type box struct {
	inside
	config  Config
	env     []string
	ports   []int
	kept    []net.Listener         // on these ports until Start, so that no other program gets one
	risky   []string               // Files for Appeared that aren't there yet
	unknown error                  // Why it isn't known what has to be protected
	fixed   map[string]os.FileInfo // Linux: what somebody outside could replace, and what it was. For Appeared
	links   map[string][]string    // Where else something open is, because of links to it in the home folder
	started []*exec.Cmd
	ways    []net.Listener
	way     Way             // Config.Way, for the boxes of Lend too
	lender  *lender         // For commands of Lend
	socket  string          // macOS: the folder of the one for Lend
	alone   bool            // It is a box of Lend itself
	quit    <-chan struct{} // Start ends early when it closes
	door    *door           // to its servers, where its ports aren't open on this computer
	pasta   string
	bash    string
	mu      sync.Mutex
}

func newBox(c Config) (b *box, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	named := home
	if home, err = filepath.EvalSymlinks(home); err != nil {
		return nil, err
	}
	if c.Helper == "" {
		if c.Helper, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	if c.Internet == Listed && (c.Way == nil || c.Own == nil) {
		return nil, errors.New("\"Only these websites\" needs a filter for the commands, and one for the agent")
	}
	if c.Internet != Listed && c.Way != nil || c.Internet == Allow && c.Own != nil {
		return nil, errors.New("a filter does nothing when the internet is open or closed")
	}
	if program, _ := os.Executable(); !hooked && c.Helper == program {
		return nil, errors.New("main has to call sandbox.Hook first") // It would do all that it does again, for each part of the sandbox
	}
	if c.Folder == "" {
		return nil, errors.New("no folder for the agent")
	}
	if c.Start == "" {
		c.Start = c.Folder
	}
	if c.Found.Folder == "" {
		if c.Found, err = repositories.Find(context.Background(), c.Folder); err != nil {
			return nil, err
		}
	}
	if err := emptied(c.Dir); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			remove(c.Dir)
		}
	}()
	if err := os.Mkdir(filepath.Join(c.Dir, "agent"), 0o700); err != nil {
		return nil, err
	}
	// Links are followed here, once, so that what is checked is what is opened
	lists := []*[]string{{c.Folder, c.Start}, &c.Agent, &c.AgentRead, &c.Open.Read, &c.Open.Write, &c.Once.Read, &c.Once.Write, {c.Dir}, {c.Helper}}
	links := map[string][]string{}
	for i, list := range lists {
		extra := i >= 3 && i <= 6
		*list = slices.Clone(*list)
		for i, p := range *list {
			if !filepath.IsAbs(p) {
				return nil, fmt.Errorf("%q isn't a full path", p)
			}
			if (*list)[i], err = filepath.EvalSymlinks(p); err != nil {
				return nil, err
			}
			if rel, err := filepath.Rel(named, p); extra && err == nil && filepath.IsLocal(rel) {
				if at := filepath.Join(home, rel); at != (*list)[i] && !slices.Contains(links[(*list)[i]], at) {
					links[(*list)[i]] = append(links[(*list)[i]], at)
				}
			}
		}
	}
	c.Folder, c.Start, c.Dir, c.Helper = (*lists[0])[0], (*lists[0])[1], (*lists[7])[0], (*lists[8])[0]
	if c.Found.Folder != c.Folder {
		return nil, fmt.Errorf("the repositories are those of %s, and not of %s", c.Found.Folder, c.Folder)
	}
	if !within(c.Start, c.Folder) || !folder(c.Start) {
		return nil, fmt.Errorf("%s isn't a folder in %s", c.Start, c.Folder)
	}
	b = &box{config: c, inside: inside{Folder: c.Folder, Start: c.Start}}
	folders := append([]string{c.Folder}, b.outside()...)
	secret := slices.Concat(c.Agent, c.AgentRead, []string{c.Dir})
	for _, f := range folders {
		if within(home, f) || within(os.TempDir(), f) || slices.Contains([]string{"/usr", "/etc", "/proc", "/dev", "/run", "/tmp", "/var"}, f) {
			return nil, fmt.Errorf("%s is too much for an agent", f)
		}
	}
	for _, open := range slices.Concat(folders, c.Open.Read, c.Open.Write, c.Once.Read, c.Once.Write) {
		for _, s := range secret {
			if within(s, open) || within(open, s) {
				return nil, fmt.Errorf("%s can't be open to commands, because of %s", open, s)
			}
		}
	}
	for _, p := range c.Protect {
		if !filepath.IsLocal(p) {
			return nil, fmt.Errorf("%q has to be inside of the folder", p)
		}
	}
	// Whoever reaches the settings of Outpost, or the socket beside them, can change permissions and approve chats
	store, err := settings.Place()
	if err != nil {
		return nil, err
	}
	place := store.Folder
	if p, err := filepath.EvalSymlinks(place); err == nil {
		place = p
	}
	for _, open := range slices.Concat(folders, c.Agent, c.AgentRead, c.Open.Read, c.Open.Write, c.Once.Read, c.Once.Write) {
		if within(place, open) || within(open, place) {
			return nil, fmt.Errorf("%s can't be open to an agent: the settings of Outpost are in %s", open, place)
		}
	}
	// Nothing is put over what is open anyway, or has to stay closed
	taken := slices.Concat(folders, secret, []string{place}, c.Open.Read, c.Open.Write, c.Once.Read, c.Once.Write)
	for p := range links {
		links[p] = slices.DeleteFunc(links[p], func(at string) bool {
			return slices.ContainsFunc(taken, func(t string) bool { return within(at, t) || within(t, at) })
		})
	}
	c.Programs = slices.DeleteFunc(slices.Clone(c.Programs), func(p string) bool {
		p, _ = filepath.EvalSymlinks(p)
		return within(place, p) || within(p, place)
	})
	programs := []string{}
	for _, p := range c.Programs {
		p, err := filepath.EvalSymlinks(p)
		if err != nil || within(home, p) || slices.ContainsFunc(secret, func(s string) bool { return within(s, p) || within(p, s) }) ||
			slices.ContainsFunc(folders, func(f string) bool { return within(p, f) || within(f, p) }) {
			continue // Nothing to open, or something that has to stay closed
		}
		programs = append(programs, p)
	}
	c.Programs = programs
	for _, d := range []string{"home", "tmp", "once"} {
		if err := os.Mkdir(filepath.Join(c.Dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	b = &box{config: c, links: links, inside: inside{Dir: c.Dir, Home: home, Prefix: filepath.Join(c.Dir, prefixName), Folder: c.Folder, Start: c.Start, Net: c.Internet != Allow, Way: c.Way != nil, Own: c.Own != nil}}
	// Dir can be in that folder. Then the agent sees that there is a folder, with only Dir in it
	b.Settings = []string{store.File(), store.Socket(), store.Log(), store.Starts(), filepath.Join(place, "credential")}
	b.Settings = append(b.Settings, siblings(place, []string{c.Dir})...)
	b.Closed = append(slices.Clone(b.Settings), place)
	b.env = environment(home)
	// Otherwise "git worktree add" and "git switch" want to write to the configuration, and complain
	b.env = append(b.env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=branch.autoSetupMerge", "GIT_CONFIG_VALUE_0=false")
	b.env = append(append(b.env, c.Env...), c.Open.Env...)
	b.EnvPass = names(slices.Concat(c.Env, c.Open.Env))
	b.EnvOnly = names(c.AgentEnv)
	return b, nil
}

// finish writes down what the part inside needs, when all the rest is known.
func (b *box) finish(opened []string) error {
	if b.unknown != nil {
		return b.unknown
	}
	b.Closed = append(b.Closed, b.config.Closed...)
	b.Closed = append(b.Closed, b.config.Agent...)
	b.Closed = append(b.Closed, b.config.AgentRead...)
	b.Closed = append(b.Closed, b.Dir)
	b.Closed = append(b.Closed, siblings(b.Home, opened)...)
	// Of what was asked for, nothing that was opened on purpose. This is the last look before the check at the start
	for _, c := range b.config.Closed {
		for _, o := range opened {
			if within(c, o) {
				return fmt.Errorf("%s has to be closed, but %s was opened", c, o)
			}
		}
	}
	slices.Sort(b.Closed)
	b.Closed = slices.Compact(b.Closed)
	data, err := json.Marshal(b.inside)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b.Dir, "box.json"), data, 0o600)
}

func (b *box) Prefix() string { return b.inside.Prefix }
func (b *box) Ports() []int   { return slices.Clone(b.ports) }

func (b *box) Commands() int {
	info, err := os.Stat(filepath.Join(b.Dir, "used"))
	if err != nil {
		return 0
	}
	return int(info.Size())
}

func (b *box) Appeared() (found []string) {
	for _, p := range b.risky {
		if _, err := os.Lstat(p); err == nil {
			found = append(found, p)
		}
	}
	for p, was := range b.fixed {
		is, err := os.Lstat(p)
		if err != nil || os.SameFile(was, is) {
			continue
		}
		if !was.IsDir() {
			found = append(found, p)
			continue
		}
		// Somebody outside deleted the folder and made it again. The new one has no fence
		for _, f := range b.Mounts.Fences {
			for _, keep := range f.Keep {
				if in := filepath.Join(p, keep); f.Path == p && exists(in) {
					found = append(found, in)
				}
			}
		}
	}
	slices.Sort(found)
	return found
}

// real is false when p isn't there, or when a part of it below the folder is a link: a mount would end up elsewhere then.
func real(folder, p string) bool {
	for ; p != folder && len(p) > len(folder); p = filepath.Dir(p) {
		if info, err := os.Lstat(p); err != nil || info.Mode()&fs.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

var token = regexp.MustCompile(`outpost-once-([0-9a-f]{32})`)

type grant struct {
	Command string
	Env     []string
}

func newName() string {
	random := make([]byte, 16)
	rand.Read(random)
	return hex.EncodeToString(random)
}

func (b *box) Once(command string) (string, error) {
	name := newName()
	data, err := json.Marshal(grant{command, b.config.Once.Env})
	if err != nil {
		return "", err
	}
	// The command stays readable, but what runs is the one that is written down here
	return ": outpost-once-" + name + "\n" + command, os.WriteFile(filepath.Join(b.Dir, "once", name), data, 0o600)
}

var loginToken = regexp.MustCompile(`outpost-login-([0-9a-f]{32})`)

// lentFor is how long the agent has until it starts the command. It does that right away.
const lentFor = time.Minute

type lent struct {
	Command, Folder string
	Read            []string
	Until           time.Time
}

func (b *box) Lend(command, folder string, read []string) (string, error) {
	if len(read) == 0 {
		return "", errors.New("no login for the command")
	}
	at, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", err
	}
	if !within(at, b.Folder) {
		return "", fmt.Errorf("%s isn't in %s", folder, b.Folder)
	}
	store, err := settings.Place()
	if err != nil {
		return "", err
	}
	never := slices.Concat(b.config.Agent, b.config.AgentRead, []string{b.Dir, store.Folder})
	if p, err := filepath.EvalSymlinks(store.Folder); err == nil {
		never = append(never, p)
	}
	for _, p := range read {
		if p, err = filepath.EvalSymlinks(p); err != nil {
			return "", err
		}
		if slices.ContainsFunc(never, func(n string) bool { return within(p, n) || within(n, p) }) {
			return "", fmt.Errorf("%s can't be open to a command", p)
		}
	}
	name := newName()
	return ": outpost-login-" + name + "\n" + command, b.keep(name, lent{command, at, slices.Clone(read), time.Now().Add(lentFor)})
}

func (b *box) Close() error {
	if b.lender != nil {
		b.lender.end() // First, because their boxes use what is in this one
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, cmd := range b.started {
		kill(cmd)
	}
	for _, l := range b.ways {
		l.Close()
	}
	if b.door != nil {
		b.door.Close()
	}
	b.letGo()
	freePorts(b.ports)
	b.ports = nil
	if b.socket != "" {
		os.RemoveAll(b.socket)
	}
	// Processes that were killed can still hold a file for a moment
	var err error
	for range 50 {
		if err = remove(b.Dir); err == nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// open answers on a listener for as long as the box is there.
func (b *box) open(w Way, l net.Listener) {
	b.ways = append(b.ways, l)
	go func() {
		defer l.Close() // When it fails, nothing goes through
		w.Serve(l)
	}()
}

// proxy has the variables with which programs find a filter. Node.js only looks at them with one of its own.
func proxy(port int, direct string) (env []string) {
	address := fmt.Sprintf("http://127.0.0.1:%d", port)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		env = append(env, name+"="+address)
	}
	return append(env, "NO_PROXY="+direct, "no_proxy="+direct, "NODE_USE_ENV_PROXY=1")
}

// ownServers don't go to the filter: a command has to reach what the agent started. The agent itself has nothing there.
const ownServers = "localhost,127.0.0.1,::1"

// answers says whether a filter is there.
func answers(port int) error {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err == nil {
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprint(c, "GET / HTTP/1.0\r\n\r\n")
		_, err = c.Read(make([]byte, 1))
	}
	if err != nil {
		return fmt.Errorf("the filter for websites doesn't answer: %w", err)
	}
	return nil
}

// The names of variables that are passed on without asking. None of them has a login in it.
func environment(home string) []string {
	env := []string{"HOME=" + home}
	for _, name := range []string{"PATH", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TERM", "COLORTERM", "TZ"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "LC_") {
			env = append(env, e)
		}
	}
	return env
}

var secretName = regexp.MustCompile(`(?i)TOKEN|SECRET|PASSW|CREDENTIAL|API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|^SSH_AUTH_SOCK$`)

// forCommands takes away what only the agent may have, also what it set by itself.
func (in *inside) forCommands(env []string) (kept []string) {
	instead := names(in.Proxy)
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if slices.Contains(instead, name) || slices.Contains(in.EnvOnly, name) || secretName.MatchString(name) && !slices.Contains(in.EnvPass, name) {
			continue
		}
		kept = append(kept, e)
	}
	return append(kept, in.Proxy...)
}

func names(env []string) (names []string) {
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		names = append(names, name)
	}
	return names
}

// within says whether p is dir, or in it.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && filepath.IsLocal(rel)
}

func folder(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// siblings lists what is in dir besides the opened paths, and goes into folders that have an opened path in them.
// In the home folder, that is everything that commands must not see: other products, logins and settings.
func siblings(dir string, opened []string) (closed []string) {
	if slices.ContainsFunc(opened, func(o string) bool { return within(dir, o) }) {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		switch {
		case slices.ContainsFunc(opened, func(o string) bool { return within(p, o) }):
		case folder(p) && slices.ContainsFunc(opened, func(o string) bool { return within(o, p) }): // Or a link to one
			closed = append(closed, siblings(p, opened)...)
		case runtime.GOOS == "darwin" && e.Type()&fs.ModeSymlink != 0: // Where it leads counts
		default:
			closed = append(closed, p)
		}
	}
	return closed
}

// emptied makes dir an empty folder that only the person can open. What was in it can be from an earlier agent.
func emptied(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return fmt.Errorf("%q can't be the folder of an agent", dir)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		if _, err := os.Lstat(filepath.Join(dir, "once")); err != nil {
			return fmt.Errorf("%s isn't empty, and not from an earlier agent", dir)
		}
	}
	if err := remove(dir); err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o700)
}

// remove also gets rid of folders that can't be written to, such as the modules of Go.
func remove(dir string) error {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

var (
	portsMu   sync.Mutex
	portsUsed = map[int]bool{}
)

// Where the ports of agents are. Linux gives those from 32768 on to outgoing connections, and Windows and macOS those from 49152 on, so one of them could be
// taken at any moment. Few programs have a fixed one in here.
const firstPort, lastPort = 22300, 23999

// takePorts finds n ports in a row that nobody uses, and keeps them until letGo. Another program can only take one between that and the moment when they are
// used: Start fails with ErrPortTaken then.
func (b *box) takePorts(n int) error {
	portsMu.Lock()
	defer portsMu.Unlock()
	step := max(n, 10)
	slots := (lastPort - firstPort + 1) / step
	for i := range slots { // each program begins somewhere else, so that two of them rarely want the same ones at the same time
		first := firstPort + (os.Getpid()+i)%slots*step
		ports := []int{}
		for p := first; p < first+n && !portsUsed[p]; p++ {
			l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p))
			if err != nil {
				break
			}
			b.kept = append(b.kept, l)
			ports = append(ports, p)
		}
		if len(ports) == n {
			for _, p := range ports {
				portsUsed[p] = true
			}
			b.ports = ports
			return nil
		}
		b.letGo()
	}
	return errors.New("no free ports for the agent")
}

// letGo is right before the agent gets its ports.
func (b *box) letGo() {
	for _, l := range b.kept {
		l.Close()
	}
	b.kept = nil
}

func freePorts(ports []int) {
	portsMu.Lock()
	defer portsMu.Unlock()
	for _, p := range ports {
		delete(portsUsed, p)
	}
}

// Remove deletes what an agent left in its folder, such as after a crash.
func Remove(dir string) error { return remove(dir) }
