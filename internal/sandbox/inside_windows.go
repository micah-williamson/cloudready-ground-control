package sandbox

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/oknormal/cloudready-outpost/internal/sandbox/psec"
)

func newLocal() (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }

// --- sandbox-outer: outside of the boxes ---

type outside struct {
	inside
	plan   plan
	dir    string
	shell  string   // The one for a command that is only text
	local  string   // A server on this computer that no box may reach
	broken []string // Shells that don't work in a box

	commands *room
	mu       sync.Mutex
	once     *room
	running  map[uint32]*command // By the process that asked for it
}

type command struct {
	job  syscall.Handle
	over bool // Someone ended it, so it isn't started again
}

// end needs the lock of outside.
func (c *command) end() {
	c.over = true
	psec.EndJob(c.job)
}

// room is a box with sandbox-stay in it.
type room struct {
	*psec.Environment
	env      []string // Goes after that of a command
	identity string
	pages    chan *os.File
}

// program is this one, where every box can start it.
func (o *outside) program() string { return filepath.Join(o.dir, "shell", "box", "box.exe") }

func outer(dir string, argv []string) error {
	in, err := load(filepath.Join(dir, "box.json"))
	if err != nil {
		return err
	}
	o := &outside{inside: in, dir: dir, running: map[uint32]*command{}}
	data, err := os.ReadFile(filepath.Join(dir, "plan.json"))
	if err == nil {
		err = json.Unmarshal(data, &o.plan)
	}
	if err != nil {
		return err
	}
	// Everything ends with Outpost, also when that crashes
	parent, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(os.Getppid()))
	if err != nil {
		return errors.New("Outpost has ended")
	}
	go func() {
		syscall.WaitForSingleObject(parent, syscall.INFINITE)
		os.Exit(1)
	}()
	for _, p := range o.plan.Held {
		// Without the right to share it for deleting, nobody can rename it for as long as this is open
		name, err := syscall.UTF16PtrFromString(p)
		if err != nil {
			return err
		}
		if _, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0); err != nil {
			return fmt.Errorf("%s can't be kept in place: %w", p, err)
		}
	}
	l, err := newLocal()
	if err != nil {
		return err
	}
	o.local = l.Addr().String()

	// The home folder of the agent is the real one, where all is closed but its login. So what programs put in there otherwise goes elsewhere
	folders := []string{"APPDATA=" + filepath.Join(o.plan.Temp, "agent", "Roaming"), "LOCALAPPDATA=" + filepath.Join(o.plan.Temp, "agent", "Local"), "TEMP=" + o.plan.Temp, "TMP=" + o.plan.Temp}
	own, commands := make(chan error, 1), make(chan error, 1)
	var agent *room
	go func() {
		look := o.inside
		look.Closed, look.EnvOnly, look.Net = append(slices.Clone(o.Settings), dir), nil, o.Own
		var err error
		agent, err = o.room(o.plan.Agent, look, append(o.env(os.Environ(), o.plan.Home), folders...), o.plan.Own, "", false)
		own <- err
	}()
	go func() {
		var err error
		o.commands, err = o.room(o.plan.Commands, o.inside, o.env(o.forCommands(os.Environ()), o.plan.Home), o.plan.Way, ownServers, true)
		commands <- err
	}()
	if err := errors.Join(<-own, <-commands); err != nil {
		return err
	}
	l.Close()
	o.shell, o.broken = usable(o.plan.Shells, func(program, line string) error {
		return try(o.commands.Environment, program, line, o.Start, append(o.env(o.forCommands(os.Environ()), o.plan.Home), o.commands.env...))
	})
	if o.shell == "" {
		return errors.New(noShell.What)
	}
	for _, port := range o.plan.Ports {
		l, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", pageAddress, port))
		if err != nil {
			return err
		}
		go o.pagesOn(l, port)
	}
	p, err := newPipe(agent.identity)
	if err != nil {
		return err
	}
	go p.serve(o.answer)
	for _, folder := range []string{"cmd", "bin", "run"} {
		if d := filepath.Join(dir, "shell", folder); exists(d) {
			if err := os.WriteFile(filepath.Join(d, pipeFile), []byte(p.name), 0o600); err != nil {
				return err
			}
		}
	}

	env := append(os.Environ(), "HOME="+o.inside.Home, "USERPROFILE="+o.inside.Home, "HOMEDRIVE="+filepath.VolumeName(o.inside.Home), "HOMEPATH="+strings.TrimPrefix(o.inside.Home, filepath.VolumeName(o.inside.Home)),
		"TMPDIR="+o.plan.Temp,
		"PATH="+filepath.Join(dir, "shell", "cmd")+";"+filepath.Join(dir, "shell", "bin")+";"+os.Getenv("PATH"), "ComSpec="+filepath.Join(dir, "shell", "cmd", "cmd.exe"))
	env = slices.Concat(env, folders, agent.env)
	// Claude Code looks for Git Bash in some folders before PATH. Other agents ignore these
	if o.shell == "bash" {
		env = append(env, "CLAUDE_CODE_GIT_BASH_PATH="+filepath.Join(dir, "shell", "bin", "bash.exe"))
	} else {
		env = append(env, "CLAUDE_CODE_USE_POWERSHELL_TOOL=1")
	}
	env = append(env, "CLAUDE_CODE_DISABLE_WINDOWS_SHELL_LAUNCHER=1") // It would start PowerShell with a program that ends before it
	// Windows changes some variables for the first program in a box. This brings them back
	set, err := json.Marshal(folders)
	if err != nil {
		return err
	}
	process, _, err := agent.Start(psec.Command{Program: o.program(), Line: joined(slices.Concat([]string{o.program(), "sandbox-agent", string(set)}, argv)), Dir: o.Start, Env: env,
		Streams: [3]syscall.Handle{syscall.Handle(os.Stdin.Fd()), syscall.Handle(os.Stdout.Fd()), syscall.Handle(os.Stderr.Fd())}})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "state"), []byte("ok"), 0o600); err != nil {
		return err
	}
	os.Exit(int(wait(process)))
	return nil
}

// wait gives the code that a program ends with.
func wait(process syscall.Handle) (code uint32) {
	syscall.WaitForSingleObject(process, syscall.INFINITE)
	if err := syscall.GetExitCodeProcess(process, &code); err != nil {
		return 1
	}
	return code
}

// env is that of a command, with a home folder of its own.
func (o *outside) env(env []string, home string) (own []string) {
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		// Names have no upper and lower case on Windows
		if slices.ContainsFunc(o.EnvOnly, func(only string) bool { return strings.EqualFold(only, name) }) {
			continue
		}
		if strings.EqualFold(name, "PATH") {
			dirs := slices.DeleteFunc(filepath.SplitList(value), func(d string) bool { return within(d, filepath.Join(o.dir, "shell")) })
			e = name + "=" + strings.Join(dirs, ";")
		}
		own = append(own, e)
	}
	return append(own, homeOf(home, o.plan.Temp, o.plan.Shells["cmd"])...)
}

func homeOf(home, temp, cmd string) []string {
	drive := filepath.VolumeName(home)
	return []string{"HOME=" + home, "USERPROFILE=" + home, "HOMEDRIVE=" + drive, "HOMEPATH=" + strings.TrimPrefix(home, drive), "APPDATA=" + filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA=" + filepath.Join(home, "AppData", "Local"), "TEMP=" + temp, "TMP=" + temp, "TMPDIR=" + temp, "ComSpec=" + cmd}
}

// What sandbox-stay is told, and what it answers.
type (
	stayConfig struct {
		inside
		Way, Pages string // Pipes
		Local      string
	}
	stayAnswer struct {
		Error string
		Port  int // Where the filter is, in the box
	}
)

// room makes a box and starts sandbox-stay in it, which checks it.
func (o *outside) room(spec psec.Spec, look inside, env []string, way, direct string, pages bool) (_ *room, err error) {
	r := &room{pages: make(chan *os.File)}
	if r.Environment, err = psec.New(spec); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			r.Environment.Close()
		}
	}()
	in, toIn, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fromOut, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	process, _, err := r.Start(psec.Command{Program: o.program(), Line: syscall.EscapeArg(o.program()) + " sandbox-stay -", Dir: o.Start, Env: env,
		Streams: [3]syscall.Handle{syscall.Handle(in.Fd()), syscall.Handle(out.Fd()), syscall.Handle(os.Stderr.Fd())}})
	in.Close()
	out.Close()
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(process)
	if r.identity, err = identity(process); err != nil {
		return nil, err
	}
	c := stayConfig{inside: look, Local: o.local}
	if way != "" {
		p, err := newPipe(r.identity)
		if err != nil {
			return nil, err
		}
		c.Way = p.name
		go p.serve(func(f *os.File, _ syscall.Handle) {
			if there, err := net.Dial("tcp4", way); err == nil {
				join(f, there)
			}
		})
	}
	if pages && len(o.plan.Ports) > 0 {
		p, err := newPipe(r.identity)
		if err != nil {
			return nil, err
		}
		c.Pages = p.name
		go func() {
			for {
				if f, _, err := p.accept(); err != nil {
					time.Sleep(50 * time.Millisecond)
				} else if f != nil {
					r.pages <- f
				}
			}
		}()
	}
	if err := json.NewEncoder(toIn).Encode(c); err != nil {
		return nil, fmt.Errorf("the check of the sandbox ended: %w", err)
	}
	late := time.AfterFunc(40*time.Second, func() { syscall.TerminateProcess(process, 1) })
	var a stayAnswer
	err = json.NewDecoder(fromOut).Decode(&a)
	late.Stop()
	if err != nil {
		return nil, fmt.Errorf("the check of the sandbox gave no answer: %w", err)
	}
	if a.Error != "" {
		return nil, errors.New(a.Error)
	}
	if a.Port != 0 {
		r.env = proxy(a.Port, direct)
	}
	return r, nil
}

// pagesOn brings the server on one port of the agent to the browser of the person.
func (o *outside) pagesOn(l net.Listener, port int) {
	for {
		c, err := l.Accept()
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go func() {
			defer c.Close()
			select {
			case f := <-o.commands.pages:
				if _, err := f.Write([]byte{byte(port >> 8), byte(port)}); err == nil {
					join(c, f)
				}
				f.Close()
			case <-time.After(10 * time.Second):
			}
		}()
	}
}

// --- Commands: from sandbox-pass to sandbox-outer ---

type request struct {
	Name    string   // What the agent started, such as "bash"
	Tail    string   // The rest of the command line, as it was
	Args    []string // The same, taken apart
	Cwd     string
	Env     []string
	Streams [3]uintptr // Handles of the one that asks
}

type response struct {
	Code  int
	Error string // Said on the error output of the command
}

func (o *outside) answer(f *os.File, h syscall.Handle) {
	r, err := o.run(f, h)
	if err != nil {
		r = response{Code: 126, Error: err.Error()}
	}
	json.NewEncoder(f).Encode(r)
	f.Read(make([]byte, 1)) // Until the other side has it
}

// An agent ends a command by the number of its process, which is that of sandbox-pass.
var killing = regexp.MustCompile(`(?i)\btaskkill(?:\.exe)?\b.*?/pid\s+(\d+)`)

func (o *outside) run(f *os.File, h syscall.Handle) (response, error) {
	client, pid, err := clientOf(h)
	if err != nil {
		return response{}, err
	}
	handed := false
	defer func() {
		if !handed {
			syscall.CloseHandle(client)
		}
	}()
	var r request
	if err := json.NewDecoder(f).Decode(&r); err != nil {
		return response{}, err
	}
	if m := killing.FindStringSubmatch(r.Name + " " + r.Tail); m != nil && (r.Name == "taskkill" || r.Name == "cmd") {
		n, _ := strconv.ParseUint(m[1], 10, 32)
		o.mu.Lock()
		running, ok := o.running[uint32(n)]
		if ok {
			running.end()
		}
		o.mu.Unlock()
		if ok {
			return response{}, nil
		}
	}
	if used, err := os.OpenFile(filepath.Join(o.dir, "used"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err != nil {
		return response{}, err
	} else {
		used.WriteString(".")
		used.Close()
	}
	if slices.Contains(o.broken, r.Name) || r.Name == "sh" && slices.Contains(o.broken, "bash") {
		return response{}, fmt.Errorf("the installed %s doesn't start in the sandbox of Windows. Use %s for commands", r.Name, o.shell)
	}
	in, c := o.commands, psec.Command{Dir: r.Cwd}
	env := o.env(o.forCommands(r.Env), o.plan.Home)
	if m := loginToken.FindStringSubmatch(r.Tail + decoded(r.Tail)); m != nil {
		l, err := o.lend(m[1])
		if err != nil {
			return response{}, err
		}
		defer l.end() // Everything that is left of it, before the agent hears that it ended
		in, env, c.Dir = l.room, l.env, l.Folder
		r.Streams[0] = 0 // Nobody saw what would come from there
		c.Program, c.Line = o.text(o.shellFor(r.Name), l.Command)
	} else if m := token.FindStringSubmatch(r.Tail + decoded(r.Tail)); m != nil {
		g, err := o.granted(m[1])
		if err != nil {
			return response{}, err
		}
		if in, err = o.forOnce(); err != nil {
			return response{}, err
		}
		env = append(o.env(o.forCommands(r.Env), o.plan.HomeOnce), g.Env...)
		c.Program, c.Line = o.text(o.shellFor(r.Name), g.Command)
	} else if r.Name != prefixName {
		c.Program = o.plan.Shells[r.Name]
		if r.Name == "taskkill" {
			c.Program = filepath.Join(filepath.Dir(o.plan.Shells["cmd"]), "taskkill.exe")
		}
		if c.Program == "" {
			return response{}, fmt.Errorf("%s doesn't work in the sandbox", r.Name)
		}
		c.Line = syscall.EscapeArg(c.Program) + " " + r.Tail
	} else if len(r.Args) == 1 {
		c.Program, c.Line = o.text(o.shell, r.Args[0])
	} else if len(r.Args) > 1 {
		if c.Program, err = find(r.Args[0], r.Cwd, env); err != nil {
			return response{}, err
		}
		c.Line = joined(append([]string{c.Program}, r.Args[1:]...))
	} else {
		return response{}, errors.New("no command")
	}
	c.Env = append(env, in.env...)

	me, _ := syscall.GetCurrentProcess()
	opened := []syscall.Handle{}
	letGo := func() { // Otherwise the agent waits for the end of its output
		for _, h := range opened {
			syscall.CloseHandle(h)
		}
	}
	for i, s := range r.Streams {
		if s == 0 || syscall.DuplicateHandle(client, syscall.Handle(s), me, &c.Streams[i], 0, false, syscall.DUPLICATE_SAME_ACCESS) != nil {
			if c.Streams[i], err = syscall.Open("NUL", syscall.O_RDWR, 0); err != nil {
				letGo()
				return response{}, err
			}
		}
		opened = append(opened, c.Streams[i])
	}
	// Git Bash crashes when its output is a file that was opened outside of its box, so it gets a pipe
	flush := func() {}
	for i := range c.Streams {
		file := c.Streams[i]
		if kind, _ := syscall.GetFileType(file); kind != syscall.FILE_TYPE_DISK {
			continue
		}
		opened = slices.DeleteFunc(opened, func(h syscall.Handle) bool { return h == file })
		pipe, end, err := throughPipe(file, i == 0)
		if err != nil {
			letGo()
			return response{}, err
		}
		c.Streams[i], opened = pipe, append(opened, pipe)
		before := flush
		flush = func() { before(); end() }
	}
	if c.Job, err = psec.NewJob(); err != nil {
		letGo()
		return response{}, err
	}
	process, _, err := in.Start(c)
	if err != nil {
		letGo()
		flush()
		syscall.CloseHandle(c.Job)
		return response{}, fmt.Errorf("%s can't be started: %w", c.Program, err)
	}
	this := &command{job: c.Job}
	o.mu.Lock()
	o.running[pid] = this
	o.mu.Unlock()
	var ended atomic.Bool
	handed = true
	done := make(chan struct{})
	go func() {
		defer syscall.CloseHandle(client)
		// Whoever asked has gone before the end, so the command goes too. What it left running after its end stays
		r, _ := syscall.WaitForSingleObject(client, syscall.INFINITE)
		o.mu.Lock()
		if r == syscall.WAIT_OBJECT_0 && !ended.Load() {
			this.end()
		}
		if o.running[pid] == this {
			delete(o.running, pid)
		}
		o.mu.Unlock()
		<-done
		syscall.CloseHandle(c.Job)
	}()
	defer close(done)
	shell := strings.TrimSuffix(strings.ToLower(filepath.Base(c.Program)), ".exe")
	again := func() bool { // Under the lock, so that nobody ends the command in between
		o.mu.Lock()
		defer o.mu.Unlock()
		if this.over {
			return false
		}
		next, _, err := in.Start(c)
		if err == nil {
			syscall.CloseHandle(process)
			process = next
		}
		return err == nil
	}
	code, before, unstarted := wait(process), uint32(0), false
	for try := 1; ; try++ {
		all := psec.Started(c.Job)
		unstarted = neverStarted(shell, code, all-before)
		if before = all; !unstarted || try == 3 || !again() {
			break
		}
		code = wait(process)
	}
	syscall.CloseHandle(process)
	letGo()
	flush()
	ended.Store(true)
	return response{Code: plain(shell, code), Error: crashed(shell, code, unstarted)}, nil
}

// throughPipe gives a pipe in place of a file, and takes the file over. After end, all that was written until then is in the file.
func throughPipe(file syscall.Handle, input bool) (pipe syscall.Handle, end func(), err error) {
	var r, w syscall.Handle
	if err := syscall.CreatePipe(&r, &w, nil, 1<<16); err != nil {
		syscall.CloseHandle(file)
		return 0, nil, err
	}
	if input { // The caller closes r, so there must be no os.File for it: that would close it a second time
		from, to := os.NewFile(uintptr(file), "file"), os.NewFile(uintptr(w), "pipe")
		go func() {
			io.Copy(to, from)
			to.Close()
			from.Close()
		}()
		return r, func() {}, nil
	}
	from, to := os.NewFile(uintptr(r), "pipe"), os.NewFile(uintptr(file), "file")
	me, _ := syscall.GetCurrentProcess()
	var own syscall.Handle
	if err := syscall.DuplicateHandle(me, w, me, &own, 0, false, syscall.DUPLICATE_SAME_ACCESS); err != nil {
		syscall.CloseHandle(w)
		from.Close()
		to.Close()
		return 0, nil, err
	}
	mark := make([]byte, 32)
	rand.Read(mark)
	m := &marker{to: to, mark: mark, seen: make(chan struct{})}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		io.Copy(m, from)
		m.Close()
		from.Close()
		to.Close()
	}()
	return w, func() { // A server that the command left running keeps the pipe open, so there may be no end of it
		var n uint32
		err := syscall.WriteFile(own, mark, &n, nil)
		syscall.CloseHandle(own)
		if err == nil {
			select {
			case <-m.seen:
			case <-closed:
			}
		}
	}, nil
}

var encoded = regexp.MustCompile(`(?i)\s[-/]e[a-z]*\s+"?([A-Za-z0-9+/=]+)`)

// decoded is a command that PowerShell gets in base64.
func decoded(tail string) string {
	for _, m := range encoded.FindAllStringSubmatch(" "+tail, -1) {
		if data, err := base64.StdEncoding.DecodeString(m[1]); err == nil && len(data) > 1 {
			text := make([]uint16, len(data)/2)
			for i := range text {
				text[i] = binary.LittleEndian.Uint16(data[2*i:])
			}
			return string(utf16.Decode(text))
		}
	}
	return ""
}

// shellFor is the shell for a command that was allowed once, after a program of this name asked for it. One of PowerShell has to stay with it.
func (o *outside) shellFor(asked string) string {
	switch {
	case asked != "pwsh" && asked != "powershell":
		return o.shell
	case o.plan.Shells["pwsh"] != "" && !slices.Contains(o.broken, "pwsh"):
		return "pwsh"
	}
	return asked
}

// text is how a command that is only text is run.
func (o *outside) text(shell, command string) (program, line string) {
	program = o.plan.Shells[shell]
	if shell == "bash" {
		return program, joined([]string{program, "-c", command})
	}
	return program, joined([]string{program, "-NoProfile", "-NonInteractive", "-Command", command})
}

func joined(args []string) string {
	line := []string{}
	for _, a := range args {
		line = append(line, syscall.EscapeArg(a))
	}
	return strings.Join(line, " ")
}

// find looks for a program as a shell would, with the PATH of the command.
func find(name, cwd string, env []string) (string, error) {
	dirs := []string{""}
	if !strings.ContainsAny(name, `\/`) {
		for _, e := range env {
			if n, v, _ := strings.Cut(e, "="); strings.EqualFold(n, "PATH") {
				dirs = filepath.SplitList(v)
			}
		}
	} else if !filepath.IsAbs(name) {
		dirs = []string{cwd}
	}
	for _, d := range dirs {
		if p, err := exec.LookPath(filepath.Join(d, name)); err == nil && filepath.IsAbs(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("there is no program %q", name)
}

// forOnce is the box for commands that the person allowed one by one.
func (o *outside) forOnce() (*room, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.once != nil {
		return o.once, nil
	}
	look := inside{Folder: o.Folder, Start: o.Start, Way: o.inside.Way}
	r, err := o.room(o.plan.Once, look, o.env(o.forCommands(os.Environ()), o.plan.HomeOnce), o.plan.Way, ownServers, false)
	if err == nil {
		o.once = r
	}
	return r, err
}

// lentRoom is the box for one command that may read a login.
type lentRoom struct {
	lent
	*room
	env []string
	dir string
}

func (o *outside) lend(name string) (l *lentRoom, err error) {
	l = &lentRoom{dir: filepath.Join(o.dir, "login-"+name[:8])}
	if err := o.taken(name, &l.lent); err != nil {
		return nil, err
	}
	if time.Now().After(l.Until) {
		return nil, errors.New("this command was allowed once, but it came too late")
	}
	if at, err := filepath.EvalSymlinks(l.Folder); err != nil || at != l.Folder {
		return nil, fmt.Errorf("%s is another folder now", l.Folder)
	}
	read := []string{}
	for _, p := range l.Read {
		if p, err = filepath.EvalSymlinks(p); err != nil {
			return nil, err
		}
		read = append(read, p)
	}
	defer func() {
		if err != nil {
			l.end()
		}
	}()
	home, temp := filepath.Join(l.dir, "home"), filepath.Join(l.dir, "tmp")
	for _, d := range []string{home, temp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	if err := showInHome(o.inside.Home, o.dir, home, slices.Concat(o.plan.Open, read)); err != nil {
		return nil, err
	}
	spec := o.plan.Lend
	spec.Read = slices.Concat(spec.Read, read)
	spec.Write = slices.Concat(spec.Write, []string{home, temp})
	look := o.inside
	look.Start = l.Folder
	look.Closed = slices.DeleteFunc(slices.Clone(o.Closed), func(p string) bool {
		return slices.ContainsFunc(append(read, l.dir), func(open string) bool { return within(p, open) || within(open, p) })
	})
	// The variables of Outpost, and not of the agent: with another PATH, the command would start other programs
	l.env = append(o.env(o.forCommands(os.Environ()), home), homeOf(home, temp, o.plan.Shells["cmd"])...)
	l.room, err = o.room(spec, look, l.env, o.plan.Way, ownServers, false)
	return l, err
}

// end returns when nothing of the command is left.
func (l *lentRoom) end() {
	if l.room != nil {
		l.room.Close()
	}
	for range 50 { // Processes that were ended can still hold a file for a moment
		if remove(l.dir) == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// --- What runs in the boxes ---

// stay checks the box that it is in, and then passes on between it and the outside for as long as the box is there.
func stay() error {
	var c stayConfig
	if err := json.NewDecoder(os.Stdin).Decode(&c); err != nil {
		return err
	}
	a := stayAnswer{}
	err := c.look(&a)
	if err != nil {
		a.Error = err.Error()
	}
	if e := json.NewEncoder(os.Stdout).Encode(a); err != nil || e != nil {
		return nil // Said already
	}
	os.Stdout.Close()
	if c.Pages != "" {
		for range 8 { // Browsers open some connections at once
			go func() {
				for {
					if err := page(c.Pages); err != nil {
						time.Sleep(200 * time.Millisecond)
					}
				}
			}()
		}
	}
	for {
		time.Sleep(time.Hour)
	}
}

func (c *stayConfig) look(a *stayAnswer) (err error) {
	for _, name := range []string{"APPDATA", "LOCALAPPDATA", "TEMP", "TMP"} { // Windows changes some, and doesn't make the folders
		if err := os.MkdirAll(os.Getenv(name), 0o700); err != nil {
			return fmt.Errorf("a command has no folder of its own: %w", err)
		}
	}
	if err := finalNames(c.Start); err != nil {
		return err
	}
	if c.Way != "" {
		if a.Port, err = toPipe(c.Way); err != nil {
			return err
		}
		if err := answers(a.Port); err != nil {
			return err
		}
	}
	c.inside.Way = false // Checked already
	open := make(chan string, 2)
	reach := func(address, what string) {
		if conn, err := net.DialTimeout("tcp", address, 700*time.Millisecond); err == nil {
			conn.Close()
			open <- what
			return
		}
		open <- ""
	}
	go reach(c.Local, "other servers of this computer")
	if c.Net {
		go reach("1.1.1.1:443", "the internet")
	} else {
		open <- ""
	}
	err = c.check()
	for range 2 {
		if what := <-open; what != "" && err == nil {
			err = fmt.Errorf("a command could open %s. So the agent isn't started", what)
		}
	}
	return err
}

// page waits for one connection of the person's browser, and brings it to the server of the agent.
func page(pipe string) error {
	f, err := dialPipe(pipe)
	if err != nil {
		return err
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(f, port); err != nil {
		f.Close()
		return err
	}
	go func() {
		defer f.Close()
		at := strconv.Itoa(int(port[0])<<8 | int(port[1]))
		for _, host := range []string{"127.0.0.1", "::1"} {
			if c, err := net.DialTimeout("tcp", net.JoinHostPort(host, at), 2*time.Second); err == nil {
				join(f, c)
				return
			}
		}
	}()
	return nil
}

// runAgent starts the agent with the variables that Windows changed for this one.
func runAgent(set string, argv []string) error {
	var env []string
	if err := json.Unmarshal([]byte(set), &env); err != nil {
		return err
	}
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		os.Setenv(name, value)
		if err := os.MkdirAll(value, 0o700); err != nil {
			return err
		}
	}
	if len(argv) == 0 {
		return errors.New("no agent")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return ended(cmd.Run())
}

func ended(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	return err
}

// pass is what runs in place of a shell: it has sandbox-outer start the real one, and waits for it.
func pass() error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	r := request{Name: strings.ToLower(strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe")), Args: os.Args[1:], Env: os.Environ()}
	pipe, err := os.ReadFile(filepath.Join(filepath.Dir(program), pipeFile))
	if err != nil {
		return err
	}
	line := syscall.GetCommandLine()
	r.Tail = afterFirst(syscall.UTF16ToString(unsafe.Slice(line, 1<<15)))
	if r.Cwd, err = os.Getwd(); err != nil {
		return err
	}
	for i, n := range []int{syscall.STD_INPUT_HANDLE, syscall.STD_OUTPUT_HANDLE, syscall.STD_ERROR_HANDLE} {
		if h, err := syscall.GetStdHandle(n); err == nil && h != syscall.InvalidHandle {
			r.Streams[i] = uintptr(h)
		}
	}
	f, err := dialPipe(string(pipe))
	if err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(r); err != nil {
		return err
	}
	var a response
	if err := json.NewDecoder(f).Decode(&a); err != nil {
		return err
	}
	if a.Error != "" {
		fmt.Fprintln(os.Stderr, said+a.Error)
	}
	os.Exit(a.Code)
	return nil
}

// afterFirst takes the name of the program off a command line, and leaves the rest as it is: programs take it apart in their own ways.
func afterFirst(line string) string {
	quoted := false
	for i, r := range line {
		switch {
		case r == '"':
			quoted = !quoted
		case (r == ' ' || r == '\t') && !quoted:
			return strings.TrimLeft(line[i:], " \t")
		}
	}
	return ""
}
