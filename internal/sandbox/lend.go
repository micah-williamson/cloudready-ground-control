//go:build linux || darwin

package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"time"
)

// A command of Box.Lend gets a login that nothing else of the agent may have. So nothing of it is in the boxes of the agent, or in a file that the
// agent could reach: what was allowed is only known here, in Outpost. In the box of the agent there is a socket. Where the command would
// start, the name of it goes there, with the output of the command. Outpost then makes a new sandbox, with the login and without anything of the
// agent, runs the command in there, and ends all that is left in it. Its home folder and /tmp are new, and gone afterwards.

type lender struct {
	box     *box
	from    net.Listener
	ctx     context.Context
	stop    func()
	mu      sync.Mutex
	lent    map[string]lent
	running sync.WaitGroup
}

// lends answers on a socket for as long as the box is there.
func (b *box) lends(l net.Listener) {
	b.lender = &lender{box: b, from: l, lent: map[string]lent{}}
	b.lender.ctx, b.lender.stop = context.WithCancel(context.Background())
	go func() {
		for {
			c, err := l.Accept()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				time.Sleep(50 * time.Millisecond) // Such as too many files
				continue
			}
			go b.lender.answer(c.(*net.UnixConn))
		}
	}()
}

// end returns when nothing of any such command is left.
func (l *lender) end() {
	l.mu.Lock()
	l.stop()
	l.mu.Unlock()
	l.from.Close()
	l.running.Wait()
}

func (b *box) keep(name string, l lent) error {
	if b.lender == nil {
		return errors.New("a command in here can't get a login")
	}
	b.lender.mu.Lock()
	defer b.lender.mu.Unlock()
	b.lender.lent[name] = l
	return nil
}

type ended struct {
	Code  int
	Error string
}

func (l *lender) answer(c *net.UnixConn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	name, control := make([]byte, 32), make([]byte, 64)
	n, length, _, _, err := c.ReadMsgUnix(name, control)
	files := received(control[:max(length, 0)])
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	if err != nil || n != len(name) || len(files) != 2 {
		return
	}
	l.mu.Lock()
	g, ok := l.lent[string(name)]
	delete(l.lent, string(name))
	if l.ctx.Err() != nil {
		l.mu.Unlock()
		return
	}
	l.running.Add(1)
	l.mu.Unlock()
	defer l.running.Done()
	c.SetDeadline(time.Time{})
	ctx, gone := context.WithCancel(l.ctx)
	defer gone()
	go func() { // Nothing more comes, so this returns when the agent stopped the command
		c.Read(make([]byte, 1))
		gone()
	}()
	e := ended{}
	if !ok || time.Now().After(g.Until) {
		err = errors.New("this command was allowed once, and has run, or it came too late")
	} else {
		e.Code, err = l.run(ctx, string(name), g, files)
	}
	if err != nil {
		e.Error = err.Error()
	}
	data, _ := json.Marshal(e)
	c.SetDeadline(time.Now().Add(10 * time.Second))
	c.Write(data)
}

// run gives the exit code of the command, once nothing of it is left.
func (l *lender) run(ctx context.Context, name string, g lent, out []*os.File) (code int, err error) {
	b, err := l.box.apart(name, g)
	if err != nil {
		return 0, err
	}
	defer func() {
		if e := b.Close(); err == nil && e != nil {
			err = e
		}
	}()
	b.quit = ctx.Done()
	cmd, started, end, err := b.only(g.Command)
	if err != nil {
		return 0, err
	}
	defer end()
	// Without an input: nobody saw what would come from there
	cmd.Stdout, cmd.Stderr = out[0], out[1]
	if err := b.Start(cmd); err != nil {
		return 0, err
	}
	if err := started(); err != nil {
		end()
		cmd.Wait()
		return 0, err
	}
	over := make(chan struct{})
	go func() {
		cmd.Wait()
		close(over)
	}()
	select {
	case <-over:
	case <-ctx.Done():
		end()
		<-over
		return 0, errors.New("the command was stopped")
	}
	status := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if status.Signaled() {
		return 128 + int(status.Signal()), nil
	}
	return status.ExitStatus(), nil
}

// apart is the sandbox for one command. It has what is open to all commands of the agent, and the login.
func (b *box) apart(name string, g lent) (*box, error) {
	c := b.config
	c.Dir, c.Start = b.Dir+"-"+name[:8], g.Folder
	c.Ports, c.Local = 0, 0
	c.Agent, c.AgentRead, c.AgentEnv, c.Once = nil, nil, nil, Extra{}
	c.Way, c.Own = nil, nil
	if b.way != nil {
		c.Way, c.Own = b.way, b.way
	}
	c.Closed = slices.Concat(c.Closed, b.config.Agent, b.config.AgentRead, []string{b.Dir})
	if !copies {
		c.Open.Read = slices.Concat(c.Open.Read, g.Read)
	}
	// Those of the start and never a new look: what the agent made since then could lead out of its folder
	places := c.Found.Places
	c.Found.Places = nil
	for _, p := range places {
		if exists(p.Path) && (p.Common == "" || exists(p.Common)) {
			c.Found.Places = append(c.Found.Places, p)
		}
	}
	c.Found.Bare = slices.DeleteFunc(slices.Clone(c.Found.Bare), func(p string) bool { return !exists(p) })
	made, err := newBox(c)
	if err != nil {
		return nil, err
	}
	if made.config.Start != g.Folder {
		made.Close()
		return nil, fmt.Errorf("%s is another folder now", g.Folder)
	}
	made.alone = true
	if err := made.build(); err != nil {
		made.Close()
		return nil, err
	}
	if copies {
		if err := made.bring(g.Read); err != nil {
			made.Close()
			return nil, err
		}
	}
	return made, nil
}

// copies is for a Mac. There, a program that cut itself loose from the command isn't found, and goes on with all that was open to it. So the
// login stays closed, and the command gets a copy that is gone when the command is.
const copies = runtime.GOOS == "darwin"

// bring puts copies of these files and folders into the home folder of the commands, for reading.
func (b *box) bring(read []string) error {
	named, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	from := []string{}
	for _, p := range read {
		if p, err = filepath.EvalSymlinks(p); err != nil {
			return err
		}
		from = append(from, p)
	}
	var bring func(p, to string, in []string) error
	bring = func(p, to string, in []string) error {
		p, err := filepath.EvalSymlinks(p)
		// What a link leads to is only brought when it is a part of the login
		if err != nil || slices.Contains(in, p) || !slices.ContainsFunc(from, func(f string) bool { return within(p, f) }) {
			return nil
		}
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(to, data, 0o400)
		}
		if !info.IsDir() {
			return nil
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		if err := os.Mkdir(to, 0o700); err != nil {
			return err
		}
		for _, e := range entries {
			if err := bring(filepath.Join(p, e.Name()), filepath.Join(to, e.Name()), append(slices.Clone(in), p)); err != nil {
				return err
			}
		}
		return os.Chmod(to, 0o500)
	}
	for _, p := range read {
		for _, home := range []string{named, b.Home} {
			rel, err := filepath.Rel(home, p)
			to := filepath.Join(b.Dir, "home", rel)
			if err != nil || !filepath.IsLocal(rel) || exists(to) { // It is there when all commands can open it
				continue
			}
			if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
				return err
			}
			if err := bring(p, to, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// lend is the other side, where the agent starts the command.
func (in *inside) lend(name string) error {
	address := &net.UnixAddr{Name: in.Lend, Net: "unix"}
	c, err := net.DialUnix("unix", nil, address)
	if err != nil {
		return errors.New("a command in here can't get a login")
	}
	if _, _, err := c.WriteMsgUnix([]byte(name), syscall.UnixRights(1, 2), nil); err != nil {
		return err
	}
	e := ended{}
	if err := json.NewDecoder(c).Decode(&e); err != nil {
		return errors.New("Outpost ended, and the command with it")
	}
	if e.Error != "" {
		return errors.New(e.Error)
	}
	os.Exit(e.Code)
	return nil
}

// received gives the files that came with a message.
func received(control []byte) (files []*os.File) {
	messages, err := syscall.ParseSocketControlMessage(control)
	if err != nil {
		return nil
	}
	for _, m := range messages {
		numbers, err := syscall.ParseUnixRights(&m)
		if err != nil {
			continue
		}
		for _, n := range numbers {
			syscall.CloseOnExec(n)
			files = append(files, os.NewFile(uintptr(n), "received"))
		}
	}
	return files
}

// entry is where a filter hears from the commands of the agent. A command with a login has a sandbox of its own, and what comes from there
// goes to the same filter in here: a filter ends with its first listener, and the socket in Dir is a file that the agent could replace.
type entry struct {
	net.Listener
	comes chan net.Conn
	over  chan struct{}
	once  sync.Once
}

func entryOf(l net.Listener) *entry {
	e := &entry{Listener: l, comes: make(chan net.Conn), over: make(chan struct{})}
	go func() {
		for {
			err := e.Serve(l)
			if errors.Is(err, net.ErrClosed) {
				e.Close()
				return
			}
			time.Sleep(50 * time.Millisecond) // Such as too many files
		}
	}()
	return e
}

func (e *entry) Accept() (net.Conn, error) {
	select {
	case c := <-e.comes:
		return c, nil
	case <-e.over:
		return nil, net.ErrClosed
	}
}

func (e *entry) Close() error {
	e.once.Do(func() { close(e.over) })
	return e.Listener.Close()
}

// Serve makes it the way out of another box too.
func (e *entry) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		select {
		case e.comes <- c:
		case <-e.over:
			c.Close()
			return net.ErrClosed
		}
	}
}
