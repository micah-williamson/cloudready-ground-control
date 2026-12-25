//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/oknormal/cloudready-outpost/internal/window"
	"github.com/oknormal/cloudready-outpost/internal/window/page"
)

const (
	// again is how long a press on the icon still belongs to the window that it closed: some desktops take the keyboard from the window first.
	again = 400 * time.Millisecond
	// title is room for what the desktop puts around a window that isn't at the icon.
	title = 60
)

var errNoScreen = errors.New("there is no screen")

// frame is one of the two windows, with the page in it.
type frame struct {
	of     *both
	in     window.Which
	window uintptr
	view   uintptr
	x11    bool

	ready   bool // the page is loaded, which is the only thing that ever is
	size    window.Size
	open    *window.Open // what it is open with, or opens with as soon as the page is there and has its size
	shown   bool
	focused bool      // it had the keyboard since it opened, so it can lose it
	closed  time.Time // when it lost the keyboard and closed for that
}

func newFrame(of *both, in window.Which) (*frame, error) {
	f := &frame{of: of, in: in, x11: of.x11}
	settings, context := settingsNew(), contextNew()
	if err := quiet(settings); err != nil {
		return nil, err
	}
	f.view = object(viewType(), []property{{"web-context", contextType(), context}, {"settings", settingsType(), settings}})
	f.window = windowNew(0)
	windowTitle(f.window, window.Titles[in])
	if icon := os.Getenv(window.Icon); icon != "" {
		windowIcon(f.window, icon, 0) // for the list of windows. It is fine without one
	}
	containerAdd(f.window, f.view)

	// The page talks with alert(), and no dialog comes up for that. The other way that WebKit has would run JavaScript in this program, and that takes a
	// signal from Go
	on(f.view, "script-dialog", func(_, dialog uintptr) uintptr { f.heard(dialogText(dialog)); return 1 })
	on(f.view, "decide-policy", func(_, decision uintptr) uintptr { f.decide(decision); return 1 })
	on(f.view, "context-menu", func(_, _ uintptr) uintptr { return 1 })
	on(f.view, "web-process-terminated", func(_, _ uintptr) uintptr { of.fail(errors.New("the web view ended")); return 0 })
	on(f.window, "delete-event", func(_, _ uintptr) uintptr { f.close(); return 1 })
	on(f.window, "focus-in-event", func(_, _ uintptr) uintptr { f.focused = true; return 0 })
	on(f.window, "focus-out-event", func(_, _ uintptr) uintptr {
		if f.shown && f.focused && f.open.At != nil {
			f.closed = time.Now()
			f.close()
		}
		return 0
	})
	f.paint()
	if in == window.Small {
		fix(f.window, 400, 400)
	}
	widgetShow(f.view)
	widgetRealize(f.window)
	viewLoad(f.view, page.HTML(in == window.Apart), 0)
	return f, nil
}

// on calls do for a signal with the object that sent it and the next argument. There are few, and they stay until the program ends.
func on(object uintptr, signal string, do func(from, what uintptr) uintptr) {
	gConnect(object, signal, purego.NewCallback(func(from, what, _, _, _ uintptr) uintptr { return do(from, what) }), 0, 0, 0)
}

// decide lets the page load once. After that nothing is ever loaded: no link, no form and nothing that was dropped on it.
func (f *frame) decide(decision uintptr) {
	if !f.ready {
		policyUse(decision)
	} else {
		policyIgnore(decision)
	}
}

func (f *frame) heard(text string) {
	said, err := window.Hear(text)
	switch {
	case err != nil:
		f.of.fail(err)
	case said.Ready:
		f.ready = true
		if f.in == window.Small {
			f.of.tell(window.Event{Hello: &window.Hello{Version: version}})
			return
		}
		f.push()
		if f.open != nil {
			f.run("open", f.open)
		}
	case said.Size != nil:
		f.size = *said.Size
		switch {
		case f.open == nil:
		case f.in == window.Small:
			f.place()
		case !f.shown:
			f.appear()
		}
	case said.Close:
		f.close()
	default:
		f.of.tell(window.Event{Act: said.Act, In: f.in})
	}
}

// push gives the page the newest state.
func (f *frame) push() {
	if f.ready && f.of.state != nil {
		f.run("state", f.of.state)
	}
}

func (f *frame) opens(o *window.Open) {
	if !f.x11 || f.in == window.Apart {
		o.At, o.Toggle = nil, false // Wayland tells no program where its windows are, so there both are windows like all others
	}
	switch {
	case f.in == window.Apart:
		was := f.open
		f.open = o
		if f.shown {
			f.front()
		}
		if f.ready && (was == nil || o.Limit) { // otherwise it stays as it is
			f.run("open", o)
		}
	case o.Toggle && (f.shown || time.Since(f.closed) < again):
		if !f.shown {
			f.says(false) // Outpost waits for an answer to each press
		}
		f.close()
	default:
		if f.shown && (f.open.At == nil) != (o.At == nil) {
			f.hide() // it goes to the icon and loses its frame, or the other way round
		} else if o.Front && o.Token == "" && !f.x11 {
			f.hide() // without a token, it only gets to the front as a new one
		}
		f.shown = false
		f.open = o
		f.size = window.Size{}
		f.run("open", o)
	}
}

// says tells Outpost whether it is open.
func (f *frame) says(open bool) { f.of.tell(window.Event{Open: &open, In: f.in}) }

// run calls a function of the page. JSON is also JavaScript, and Go writes it so that it can't end the script that it is in.
func (f *frame) run(function string, value any) {
	text, err := json.Marshal(value)
	if err != nil {
		f.of.fail(err)
		return
	}
	viewRun(f.view, "outpost."+function+"("+string(text)+")", -1, 0, 0, 0, 0, 0)
}

func (f *frame) close() {
	f.says(false) // also when it was closed already: Outpost waits for this after each press on the icon
	f.open = nil
	f.hide()
}

func (f *frame) hide() {
	f.shown, f.focused = false, false
	widgetHide(f.window)
}

// place puts the small window where it belongs, with the size that the page has now.
func (f *frame) place() {
	first := !f.shown
	at := f.open.At
	if first {
		windowDecorated(f.window, at == nil)
		windowSkipTaskbar(f.window, at != nil)
		windowSkipPager(f.window, at != nil)
		windowKeepAbove(f.window, at != nil)
		windowFocusOnMap(f.window, f.open.Front) // a question that comes by itself must not get what someone types elsewhere
		if at == nil {
			windowPosition(f.window, 1) // in the middle
		}
	}
	where := f.where()
	if w, h := int32(where.W), int32(where.H); f.x11 {
		fix(f.window, w, h)
	} else { // GTK draws the frame itself there, with a shadow
		frameW, frameH := around(f.window, f.view, w, h)
		fixWith(f.window, w, h, frameW, frameH)
	}
	if visible := widgetVisible(f.window); f.x11 && !visible {
		windowMove(f.window, int32(where.X), int32(where.Y))
	} else if f.x11 && at != nil { // one that isn't at the icon can have been moved by the person since
		moveFixed(f.window, int32(where.X), int32(where.Y), int32(where.W), int32(where.H))
	}
	if first {
		f.show()
	}
}

// appear shows the settings, in the middle and with the size that the page wants at first. After that, both are up to the person.
func (f *frame) appear() {
	where := f.where()
	atLeast(f.window, int32(min(window.Least.W, where.W)), int32(min(window.Least.H, where.H)))
	windowUnmaximize(f.window) // it can have been closed like that
	windowUnminimize(f.window)
	windowPosition(f.window, 1)
	windowResize(f.window, int32(where.W), int32(where.H))
	if f.x11 {
		windowMove(f.window, int32(where.X), int32(where.Y))
	}
	f.show()
}

func (f *frame) show() {
	f.shown = true
	if f.open.Token != "" {
		windowToken(f.window, f.open.Token)
	}
	widgetShow(f.window)
	if f.open.Front {
		f.present()
	}
	widgetFocus(f.view)
	f.says(true)
}

// front brings the settings to the front as they are, also when they are minimized.
func (f *frame) front() {
	if f.open.Token != "" {
		windowToken(f.window, f.open.Token)
	}
	f.present()
	f.says(true)
}

func (f *frame) present() {
	now := uint32(0)
	if f.x11 {
		now = serverTime(widgetWindow(f.window))
	}
	windowPresent(f.window, now)
}

func (f *frame) where() window.Rect {
	display := displayDefault()
	at := f.open.At
	var monitor uintptr
	if at != nil {
		monitor = displayMonitorAt(display, int32(at.X), int32(at.Y))
	} else if monitor = displayPrimary(display); monitor == 0 {
		monitor = displayMonitor(display, 0)
	}
	var area [4]int32
	monitorWorkarea(monitor, unsafe.Pointer(&area))
	free := window.Rect{X: int(area[0]), Y: int(area[1]), W: int(area[2]), H: int(area[3])}
	if at == nil {
		free.H -= title
	}
	return window.Place(at, f.size, free, window.Gap)
}

// later runs something on the thread of GTK.
func later(do func()) {
	waiting.Lock()
	waiting.all = append(waiting.all, do)
	waiting.Unlock()
	gIdleAdd(next, 0)
}

var waiting struct {
	sync.Mutex
	all []func()
}

var next = purego.NewCallback(func(uintptr) uintptr {
	waiting.Lock()
	all := waiting.all
	waiting.all = nil
	waiting.Unlock()
	for _, do := range all {
		do()
	}
	return 0 // once
})
