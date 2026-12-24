//go:build linux

package window

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Program is the file with the window. It is in the same folder as Outpost, and from the same release.
const Program = "outpost-window"

// Times are how long things can take.
type Times struct {
	Start time.Duration // until the window could open, after its program was started
	Open  time.Duration // until it is open
	Idle  time.Duration // for how long the program stays after the window was closed, so that it opens at once the next time
}

// Usual are the times outside of tests.
var Usual = Times{Start: 20 * time.Second, Open: 5 * time.Second, Idle: 5 * time.Minute}

// Config is what a Window works with.
type Config struct {
	Program string // the full path of outpost-window
	Version string // of Outpost
	Times   Times
	// Environment gives the variables for a program that shows something, or nil when there is no screen.
	Environment func() []string
	// Act does what was pressed. It only gets what State.Allows, one at a time. Nothing else is heard until it returns, and it must not call End.
	Act func(Action)
	// Shown is called when the window opened and when it closed, however that came. It must not call End or Open.
	Shown func(open bool)
	// Lost is called once when the window can't open any more. Then the menu takes over.
	Lost func(error)
	Log  func(string, ...any)
}

// Beside gives the path of the window for the program of Outpost.
func Beside(outpost string) string { return filepath.Join(filepath.Dir(outpost), Program) }

// Window is the window of Outpost, for the rest of the program. Its own program only runs while it is open, and for a while after that.
type Window struct {
	config Config

	opening sync.Mutex // one press after the other
	mu      sync.Mutex
	state   *State
	runs    *process
	deaths  int
	lost    bool
	ended   bool
}

// New starts nothing yet.
func New(c Config) *Window { return &Window{config: c} }

// Show says what is in the window from now on.
func (w *Window) Show(s State) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state = &s
	if w.runs != nil {
		w.runs.push(Order{State: &s})
	}
}

// Try says whether the window could open here. It starts it completely, without showing it.
func (w *Window) Try() error {
	w.opening.Lock()
	defer w.opening.Unlock()
	_, err := w.start()
	return err
}

// Open opens the window, and gives an error when it didn't. When it can't open any more, Lost was called.
func (w *Window) Open(o Open) error {
	w.opening.Lock()
	defer w.opening.Unlock()
	for {
		p, err := w.start()
		if err != nil {
			return err
		}
		p.rest(0)
		drain(p.open)
		p.push(Order{Open: &o})
		select {
		case <-p.open:
			return nil
		case <-p.over:
			if p.wanted() { // it had been closed for so long that it ended just now
				continue
			}
			return errors.New("the window ended")
		case <-time.After(w.config.Times.Open):
			return w.lose(errors.New("the window didn't open in time"))
		}
	}
}

// Close closes the window, when it is open.
func (w *Window) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.runs != nil {
		w.runs.push(Order{Close: true})
	}
}

// End ends the program of the window. It doesn't open any more.
func (w *Window) End() {
	w.mu.Lock()
	w.ended = true
	p := w.runs
	w.mu.Unlock()
	if p != nil {
		p.end()
		<-p.over
	}
}

func (w *Window) lose(err error) error {
	w.mu.Lock()
	p, first := w.runs, !w.lost && !w.ended
	w.lost = true
	w.mu.Unlock()
	if p != nil {
		p.command.Process.Kill()
	}
	if first {
		w.config.Log("The window can't open, so the icon has the menu: %v", err)
		w.config.Lost(err)
	}
	return err
}

func (w *Window) start() (*process, error) {
	w.mu.Lock()
	p, lost, ended := w.runs, w.lost, w.ended
	w.mu.Unlock()
	switch {
	case ended:
		return nil, errors.New("Outpost ends")
	case lost:
		return nil, errors.New("the window can't open here")
	case p != nil && !p.wanted():
		return p, nil
	case p != nil:
		<-p.over
	}
	p, err := w.run()
	if err != nil {
		return nil, w.lose(err)
	}
	return p, nil
}

// process is the program of the window while it runs.
type process struct {
	command *exec.Cmd
	in      io.WriteCloser
	said    tail
	hello   chan string
	open    chan bool
	over    chan struct{} // closes when it has ended
	more    chan struct{}

	mu     sync.Mutex
	orders []Order
	ending bool // Outpost wants it to end
	shown  bool // the window is open
	idle   *time.Timer
}

func (w *Window) run() (*process, error) {
	environment := w.config.Environment()
	if environment == nil {
		return nil, errors.New("there is no screen")
	}
	p := &process{command: exec.Command(w.config.Program), hello: make(chan string, 1), open: make(chan bool, 1), over: make(chan struct{}), more: make(chan struct{}, 1)}
	p.command.Env, p.command.Dir, p.command.Stderr = environment, "/", &p.said
	in, err := p.command.StdinPipe()
	if err != nil {
		return nil, err
	}
	p.in = in
	out, err := p.command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := p.command.Start(); err != nil {
		return nil, err
	}
	go p.write()
	go func() {
		wrong := Read(out, func(e Event) { w.heard(p, e) })
		if wrong != nil {
			p.command.Process.Kill()
		}
		err := errors.Join(wrong, p.command.Wait())
		w.over(p, err)
	}()
	select {
	case version := <-p.hello:
		if version != w.config.Version {
			p.end()
			return nil, fmt.Errorf("%s has version %s, and Outpost %s. Install both again", w.config.Program, version, w.config.Version)
		}
	case <-p.over:
		return nil, fmt.Errorf("it ended: %s", p.said.String())
	case <-time.After(w.config.Times.Start):
		p.command.Process.Kill()
		return nil, errors.New("it didn't start in time")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case <-p.over:
		return nil, fmt.Errorf("it ended: %s", p.said.String())
	default:
	}
	if w.ended {
		p.end()
		return nil, errors.New("Outpost ends")
	}
	w.runs = p
	if w.state != nil {
		p.push(Order{State: w.state})
	}
	p.rest(w.config.Times.Idle)
	return p, nil
}

func (w *Window) heard(p *process, e Event) {
	switch {
	case e.Hello != nil:
		offer(p.hello, e.Hello.Version)
	case e.Open != nil:
		if *e.Open {
			p.rest(0)
		} else {
			p.rest(w.config.Times.Idle)
		}
		w.shows(p, *e.Open)
		offer(p.open, *e.Open)
	default:
		w.mu.Lock()
		state := w.state
		if w.runs != p {
			state = nil
		}
		w.mu.Unlock()
		if state == nil {
			return
		}
		if err := state.Allows(*e.Act); err != nil {
			w.config.Log("%q was pressed in the window, and not done: %v", e.Act.Do, err)
			return
		}
		w.config.Act(*e.Act)
	}
}

// shows tells Outpost when that is new.
func (w *Window) shows(p *process, open bool) {
	p.mu.Lock()
	same := p.shown == open
	p.shown = open
	p.mu.Unlock()
	if !same {
		w.config.Shown(open)
	}
}

// over is after the program has ended. Once can happen, such as when the memory was full: then the next press starts it again.
func (w *Window) over(p *process, err error) {
	wanted := p.wanted()
	w.mu.Lock()
	was := w.runs == p
	if was {
		w.runs = nil
	}
	if was && !wanted {
		w.deaths++
	}
	often := w.deaths > 1
	w.mu.Unlock()
	defer w.shows(p, false)
	close(p.over)
	if !was || wanted {
		return
	}
	w.config.Log("The window ended by itself: %v. %s", err, p.said.String())
	if often {
		w.lose(errors.New("it ended by itself twice"))
	}
}

// push gives it an order without waiting for it. A state that it didn't get yet is replaced by the next one.
func (p *process) push(o Order) {
	p.mu.Lock()
	if n := len(p.orders); n > 0 && o.State != nil && p.orders[n-1].State != nil {
		p.orders[n-1] = o
	} else {
		p.orders = append(p.orders, o)
	}
	p.mu.Unlock()
	offer(p.more, struct{}{})
}

func (p *process) write() {
	for {
		select {
		case <-p.over:
			return
		case <-p.more:
		}
		p.mu.Lock()
		orders := p.orders
		p.orders = nil
		p.mu.Unlock()
		for _, o := range orders {
			if Write(p.in, o) != nil {
				p.command.Process.Kill()
				return
			}
		}
	}
}

// end closes its input, which is how it knows. One that doesn't listen is killed.
func (p *process) end() {
	p.mu.Lock()
	p.ending = true
	p.mu.Unlock()
	p.in.Close()
	time.AfterFunc(2*time.Second, func() { p.command.Process.Kill() })
}

func (p *process) wanted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ending
}

// rest ends it after some time, or not any more with 0.
func (p *process) rest(after time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	if after > 0 {
		p.idle = time.AfterFunc(after, p.end)
	}
}

func offer[T any](to chan T, one T) {
	select {
	case to <- one:
	default:
	}
}

func drain[T any](from chan T) {
	select {
	case <-from:
	default:
	}
}

// tail keeps the end of what a program says about its errors. WebKit says a lot that isn't one.
type tail struct {
	mu   sync.Mutex
	text []byte
}

const longestTail = 1000

func (t *tail) Write(text []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.text = append(t.text, text...)
	if n := len(t.text); n > longestTail {
		t.text = append([]byte(nil), t.text[n-longestTail:]...)
	}
	return len(text), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.text), "?"))
}
