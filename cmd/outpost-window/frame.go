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
	name = "CloudReady Outpost"
	// again is how long a press on the icon still belongs to the window that it closed: some desktops take the keyboard from the window first.
	again = 400 * time.Millisecond
	// title is room for what the desktop puts around a window that isn't at the icon.
	title = 60
)

// frame is what holds the page.
type frame struct {
	tell   func(window.Event)
	window uintptr
	view   uintptr
	x11    bool
	failed error

	version string
	loading bool // the page itself, which is the only thing that is ever loaded
	ready   bool
	size    window.Size
	state   []byte
	open    *window.Open // what it is open with, or opens with as soon as the page has its size
	shown   bool
	focused bool      // it had the keyboard since it opened, so it can lose it
	closed  time.Time // when it lost the keyboard and closed for that
}

func newFrame(tell func(window.Event)) (*frame, error) {
	gSetProgram("cloudready-outpost") // the desktop puts the window to the icon of Outpost by this
	if !gInitCheck(0, 0) {
		return nil, errors.New("there is no screen")
	}
	f := &frame{tell: tell, x11: gTypeName(displayDefault()) == "GdkX11Display" && serverTime != nil, loading: true}
	settings, context := settingsNew(), contextNew()
	if err := quiet(settings); err != nil {
		return nil, err
	}
	f.view = object(viewType(), []property{{"web-context", contextType(), context}, {"settings", settingsType(), settings}})
	f.window = windowNew(0)
	windowTitle(f.window, name)
	if icon := os.Getenv(window.Icon); icon != "" {
		windowIcon(f.window, icon, 0) // for the list of windows. It is fine without one
	}
	containerAdd(f.window, f.view)

	// The page talks with alert(), and no dialog comes up for that. The other way that WebKit has would run JavaScript in this program, and that takes a
	// signal from Go
	f.on(f.view, "script-dialog", func(_, dialog uintptr) uintptr { f.heard(dialogText(dialog)); return 1 })
	f.on(f.view, "decide-policy", func(_, decision uintptr) uintptr { f.decide(decision); return 1 })
	f.on(f.view, "context-menu", func(_, _ uintptr) uintptr { return 1 })
	f.on(f.view, "web-process-terminated", func(_, _ uintptr) uintptr { f.fail(errors.New("the web view ended")); return 0 })
	f.on(f.window, "delete-event", func(_, _ uintptr) uintptr { f.close(); return 1 })
	f.on(f.window, "focus-in-event", func(_, _ uintptr) uintptr { f.focused = true; return 0 })
	f.on(f.window, "focus-out-event", func(_, _ uintptr) uintptr {
		if f.shown && f.focused && f.open.At != nil {
			f.closed = time.Now()
			f.close()
		}
		return 0
	})
	f.follow()
	fix(f.window, 400, 400)
	widgetShow(f.view)
	widgetRealize(f.window)
	viewLoad(f.view, page.HTML(), 0)
	return f, nil
}

// on calls do for a signal with the object that sent it and the next argument. There are few, and they stay until the program ends.
func (f *frame) on(object uintptr, signal string, do func(from, what uintptr) uintptr) {
	gConnect(object, signal, purego.NewCallback(func(from, what, _, _, _ uintptr) uintptr { return do(from, what) }), 0, 0, 0)
}

func (f *frame) fail(err error) { f.failed = err; gMainQuit() }

// decide lets the page load once. After that nothing is ever loaded: no link, no form and nothing that was dropped on it.
func (f *frame) decide(decision uintptr) {
	if f.loading && !f.ready {
		policyUse(decision)
	} else {
		policyIgnore(decision)
	}
}

func (f *frame) heard(text string) {
	said, err := window.Hear(text)
	switch {
	case err != nil:
		f.fail(err)
	case said.Ready:
		f.ready = true
		f.tell(window.Event{Hello: &window.Hello{Version: version}})
	case said.Size != nil:
		f.size = *said.Size
		if f.open != nil {
			f.place()
		}
	case said.Close:
		f.close()
	default:
		f.tell(window.Event{Act: said.Act})
	}
}

func (f *frame) do(o window.Order) {
	if o.Open != nil && !f.x11 {
		o.Open.At, o.Open.Toggle = nil, false // Wayland tells no program where its windows are, so it is a window like all others
	}
	switch {
	case o.State != nil:
		f.run("state", o.State)
	case o.Close:
		f.close()
	case o.Open.Toggle && (f.shown || time.Since(f.closed) < again):
		if !f.shown {
			f.tell(window.Event{Open: new(bool)}) // Outpost waits for an answer to each press
		}
		f.close()
	default:
		if f.shown && (f.open.At == nil) != (o.Open.At == nil) {
			f.hide() // it goes to the icon and loses its frame, or the other way round
		} else if o.Open.Front && o.Open.Token == "" && !f.x11 {
			f.hide() // without a token, it only gets to the front as a new one
		}
		f.shown = false
		f.open = o.Open
		f.size = window.Size{}
		f.run("open", o.Open)
	}
}

// run calls a function of the page. JSON is also JavaScript, and Go writes it so that it can't end the script that it is in.
func (f *frame) run(function string, value any) {
	text, err := json.Marshal(value)
	if err != nil {
		f.fail(err)
		return
	}
	viewRun(f.view, "outpost."+function+"("+string(text)+")", -1, 0, 0, 0, 0, 0)
}

func (f *frame) close() {
	f.tell(window.Event{Open: new(bool)}) // also when it was closed already: Outpost waits for this after each press on the icon
	f.open = nil
	f.hide()
}

func (f *frame) hide() {
	f.shown, f.focused = false, false
	widgetHide(f.window)
}

// place puts the window where it belongs, with the size that the page has now.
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
	if f.x11 && (at != nil || !widgetVisible(f.window)) { // one that isn't at the icon can have been moved by the person since
		windowMove(f.window, int32(where.X), int32(where.Y))
	}
	if !first {
		return
	}
	f.shown = true
	if f.open.Token != "" {
		windowToken(f.window, f.open.Token)
	}
	widgetShow(f.window)
	if f.open.Front {
		now := uint32(0)
		if f.x11 {
			now = serverTime(widgetWindow(f.window))
		}
		windowPresent(f.window, now)
	}
	widgetFocus(f.view)
	f.tell(window.Event{Open: &f.shown})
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
