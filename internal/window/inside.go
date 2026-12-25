package window

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"
)

// On macOS and Windows, the window is in this program, in the web view of the system. This is all of it that is the same on both, and it is tried
// without either of them. What is different is a view.

// view is the page in a web view, in a window of the system. There is one for each of the two windows. All of it is called on the thread of the views.
type view interface {
	// run runs a script in the page.
	run(script string)
	// place puts the window where it belongs, for a page of this size. The first time after it was hidden, it also shows it. That of the settings only
	// gets this first time.
	place(o Open, size Size, first bool)
	// front brings that of the settings to the front as it is, also when it was minimized.
	front()
	hide()
	// end takes it away, with everything that it kept.
	end()
}

// hears is what a view tells, on its thread. It can also tell something while one of its functions is running.
type hears struct {
	said   func(string) // by the page
	left   func()       // something else has the keyboard now, or was pressed
	close  func()       // the system wants to close it, such as with the cross in its frame
	quit   func()       // the person wants Outpost to end, such as in the Dock
	moved  func()       // the screen or its scale is another one
	failed func(error)  // it can't go on
}

// system is macOS or Windows.
type system struct {
	// later runs something on the thread of the views, one after the other, and doesn't wait for it.
	later func(do func())
	// on says whether this is that thread.
	on func() bool
	// make starts the view of a window with this page. What goes wrong later is told with failed.
	make func(c Config, in Which, html string, h hears) (view, error)
}

// again is how long a press on the icon still belongs to the window that it closed: the system takes the keyboard from the window first.
const again = 400 * time.Millisecond

// inside is the two windows of Outpost, for the rest of the program. The web view of each is only there while it is open, and for a while after that.
type inside struct {
	config Config
	system system
	page   func(settings bool) string
	acts   chan act
	done   chan struct{} // closes with End

	opening sync.Mutex // one press after the other
	mu      sync.Mutex
	state   *State
	runs    map[Which]*held
	deaths  map[Which]int
	lost    bool
	ended   bool
}

type act struct {
	from *held
	Action
}

func newInside(c Config, s system, page func(settings bool) string) *inside {
	w := &inside{config: c, system: s, page: page, acts: make(chan act, 100), done: make(chan struct{}), runs: map[Which]*held{}, deaths: map[Which]int{}}
	go w.work()
	return w
}

// Show says what is in the windows from now on.
func (w *inside) Show(s State) {
	w.mu.Lock()
	w.state = &s
	w.mu.Unlock()
	for _, p := range w.all() {
		w.system.later(p.push)
	}
}

// all gives the web views that are there.
func (w *inside) all() []*held {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Collect(maps.Values(w.runs))
}

// Try says whether the windows could open here. It starts the small one completely, without showing it.
func (w *inside) Try() error {
	w.opening.Lock()
	defer w.opening.Unlock()
	_, err := w.start(Small)
	return err
}

// Open opens one of the windows, and gives an error when it didn't. When it can't open any more, Lost was called.
func (w *inside) Open(o Open) error {
	w.opening.Lock()
	defer w.opening.Unlock()
	for {
		p, err := w.start(o.In())
		if err != nil {
			return err
		}
		answer := make(chan struct{})
		w.system.later(func() { p.do(o, answer) })
		select {
		case <-answer:
			return nil
		case <-p.over:
			if p.err == nil { // it had been closed for so long that it ended just now
				continue
			}
			return errors.New("the window ended")
		case <-time.After(w.config.Times.Open):
			return w.lose(errors.New("the window didn't open in time"))
		}
	}
}

// Close closes this window, when it is open.
func (w *inside) Close(in Which) {
	w.mu.Lock()
	p := w.runs[in]
	w.mu.Unlock()
	if p != nil {
		w.system.later(p.close)
	}
}

// End takes both windows away. They don't open any more. On macOS, call it on the main thread, or while that still runs.
func (w *inside) End() {
	w.mu.Lock()
	first := !w.ended
	w.ended = true
	w.mu.Unlock()
	if first {
		close(w.done)
	}
	for _, p := range w.all() {
		w.end(p)
	}
}

// end waits, but not for ever: the program can be ending, and then nothing runs on the thread of the views any more.
func (w *inside) end(p *held) {
	if w.system.on() {
		p.end(nil)
		return
	}
	w.system.later(func() { p.end(nil) })
	select {
	case <-p.over:
	case <-time.After(4 * time.Second):
	}
}

func (w *inside) lose(err error) error {
	w.mu.Lock()
	first := !w.lost && !w.ended
	w.lost = true
	w.mu.Unlock()
	for _, p := range w.all() {
		w.system.later(func() { p.end(nil) })
	}
	if first {
		w.config.Log("The window can't open, so the icon has the menu: %v", err)
		w.config.Lost(err)
	}
	return err
}

func (w *inside) start(which Which) (*held, error) {
	w.mu.Lock()
	if w.ended || w.lost {
		defer w.mu.Unlock()
		if w.ended {
			return nil, errors.New("Outpost ends")
		}
		return nil, errors.New("the window can't open here")
	}
	p := w.runs[which]
	if p == nil {
		p = &held{in: w, which: which, ready: make(chan struct{}), over: make(chan struct{})}
		w.runs[which] = p
		w.system.later(p.start)
	}
	w.mu.Unlock()
	select {
	case <-p.ready:
		return p, nil
	case <-p.over:
		if p.err == nil {
			return nil, errors.New("Outpost ends")
		}
		return nil, w.lose(p.err)
	case <-time.After(w.config.Times.Start):
		return nil, w.lose(errors.New("the web view didn't start in time"))
	}
}

// work does what was pressed, one after the other, away from the thread of the views.
func (w *inside) work() {
	for {
		select {
		case <-w.done:
			return
		case a := <-w.acts:
			w.mu.Lock()
			state := w.state
			if w.runs[a.from.which] != a.from || w.ended {
				state = nil
			}
			w.mu.Unlock()
			if state == nil {
				continue
			}
			if err := state.Allows(a.Action); err != nil {
				w.config.Log("%q was pressed in the window, and not done: %v", a.Do, err)
				continue
			}
			w.config.Act(a.from.which, a.Action)
		}
	}
}

// held is the web view of one window, from its start to its end. Everything in it is only used on the thread of the views, besides ready, over, and err after over.
type held struct {
	in    *inside
	which Which
	ready chan struct{} // closes when the page can show something
	over  chan struct{} // closes when it has ended
	err   error         // why it ended, when nobody wanted that

	view   view
	loaded bool
	ended  bool
	has    *State // what the page shows
	size   Size
	open   *Open // what it is open with, or opens with as soon as the page has its size
	shown  bool
	told   bool          // Outpost knows that it is open
	left   time.Time     // when something else took the keyboard, and it closed for that
	answer chan struct{} // closes when it is open, or closed again
	idle   *time.Timer
}

func (p *held) start() {
	if p.ended {
		return
	}
	v, err := p.in.system.make(p.in.config, p.which, p.in.page(p.which == Apart), hears{
		said: p.heard,
		left: func() {
			if p.shown && p.open.At != nil {
				p.left = time.Now()
				p.close()
			}
		},
		close: p.close,
		quit:  func() { p.pressed(Action{Do: Quit}) },
		moved: func() {
			if p.shown && p.which == Small {
				p.view.place(*p.open, p.size, false)
			}
		},
		failed: p.end,
	})
	switch {
	case err != nil:
		p.end(err)
	case p.ended: // it failed before it was here
		v.end()
	default:
		p.view = v
	}
}

// end is for good. Without an error, Outpost wanted it.
func (p *held) end(err error) {
	if p.ended {
		return
	}
	p.ended, p.shown, p.open, p.err = true, false, nil, err
	p.rest(0)
	if p.view != nil {
		p.view.end()
	}
	w := p.in
	w.mu.Lock()
	if w.runs[p.which] == p {
		delete(w.runs, p.which)
	}
	if err != nil && p.loaded {
		w.deaths[p.which]++
	}
	often := err != nil && w.deaths[p.which] > 1
	w.mu.Unlock()
	p.tell(false)
	close(p.over)
	if err != nil && p.loaded {
		w.config.Log("The window ended by itself: %v", err)
	}
	if often { // once can happen, such as when the memory was full: then the next press starts it again
		go w.lose(errors.New("it ended by itself twice"))
	}
}

func (p *held) heard(text string) {
	if p.ended {
		return
	}
	said, err := Hear(text)
	switch {
	case err != nil:
		p.end(err)
	case said.Ready:
		if !p.loaded {
			p.loaded = true
			p.push()
			p.rest(p.in.config.Times.Idle)
			close(p.ready)
		}
	case said.Size != nil:
		p.size = *said.Size
		if p.open != nil && (p.which == Small || !p.shown) {
			p.show()
		}
	case said.Close:
		p.close()
	default:
		p.pressed(*said.Act)
	}
}

func (p *held) pressed(a Action) {
	select {
	case p.in.acts <- act{p, a}:
	default: // nobody presses that often
	}
}

// push gives the page the newest state.
func (p *held) push() {
	p.in.mu.Lock()
	state := p.in.state
	p.in.mu.Unlock()
	if p.ended || !p.loaded || state == nil || state == p.has {
		return
	}
	p.has = state
	p.run("state", state)
}

// run calls a function of the page. JSON is also JavaScript, and Go writes it so that it can't end the script that it is in.
func (p *held) run(function string, value any) {
	text, err := json.Marshal(value)
	if err != nil {
		p.end(err)
		return
	}
	p.view.run("outpost." + function + "(" + string(text) + ")")
}

func (p *held) do(o Open, answer chan struct{}) {
	if p.ended {
		return
	}
	p.answered()
	p.answer = answer
	if p.which == Apart {
		o.At, o.Toggle = nil, false
		if p.shown {
			if o.Limit {
				p.run("open", o)
			}
			p.view.front()
			p.answered()
			return
		}
	}
	if o.Toggle && (p.shown || time.Since(p.left) < again) {
		p.close()
		return
	}
	p.rest(0)
	anew := p.shown && (p.open.At == nil) != (o.At == nil)
	p.shown, p.open, p.size = false, &o, Size{}
	if anew { // it goes to the icon and loses its frame, or the other way round
		p.view.hide()
	}
	p.run("open", o)
}

func (p *held) show() {
	first := !p.shown
	p.shown = true
	p.view.place(*p.open, p.size, first)
	if first && p.shown { // something else can have taken the keyboard while it came up, and then it is closed again
		p.tell(true)
		p.answered()
	}
}

func (p *held) close() {
	if p.ended || p.view == nil {
		return
	}
	if p.open != nil {
		p.open, p.shown = nil, false // first, because the system says that it lost the keyboard while it is hidden
		p.view.hide()
		p.rest(p.in.config.Times.Idle)
		p.tell(false)
	}
	p.answered()
}

// tell says whether it is open, when that is new.
func (p *held) tell(open bool) {
	if p.told != open {
		p.told = open
		p.in.config.Shown(p.which, open)
	}
}

func (p *held) answered() {
	if p.answer != nil {
		close(p.answer)
		p.answer = nil
	}
}

// rest ends it after some time, or not any more with 0.
func (p *held) rest(after time.Duration) {
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	if after > 0 {
		var t *time.Timer
		t = time.AfterFunc(after, func() {
			p.in.system.later(func() {
				if p.idle == t {
					p.end(nil)
				}
			})
		})
		p.idle = t
	}
}
