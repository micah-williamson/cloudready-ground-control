//go:build darwin && cgo

package window

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit

#include <stdlib.h>
#include "webkit_darwin.h"
*/
import "C"

import (
	"errors"
	"runtime/cgo"
	"unsafe"

	"github.com/oknormal/cloudready-outpost/internal/window/page"
)

// Window is the two windows of Outpost, for the rest of the program. They are in the web view of macOS, and on the main thread, which systray.Run has.
type Window = inside

// New starts nothing yet.
func New(c Config) *Window {
	return newInside(c, system{later: later, on: func() bool { return bool(C.windowOnMain()) }, make: open}, page.HTML)
}

func later(do func()) { C.windowLater(C.uintptr_t(cgo.NewHandle(do))) }

//export outpostDo
func outpostDo(what C.uintptr_t) {
	h := cgo.Handle(what)
	do := h.Value().(func())
	h.Delete()
	do()
}

// heard is what each window that is there now tells. Only the main thread uses it.
var heard [2]hears

//export outpostSaid
func outpostSaid(which C.int, text *C.char) { heard[which].said(C.GoString(text)) }

//export outpostHappened
func outpostHappened(which, what C.int) {
	h := heard[which]
	switch what {
	case C.windowLeft:
		h.left()
	case C.windowClose:
		h.close()
	case C.windowMoved:
		h.moved()
	case C.windowQuit:
		h.quit()
	case C.windowFailed:
		h.failed(errors.New("the web view ended"))
	}
}

// panel is the view of one of the two windows, by its number in webkit_darwin.m.
type panel C.int

func open(c Config, in Which, html string, h hears) (view, error) {
	p := panel(C.windowSmall)
	if in == Apart {
		p = C.windowApart
	}
	heard[p] = h
	text, title, icon := C.CString(html), C.CString(Titles[in]), C.CString(c.Icon)
	defer C.free(unsafe.Pointer(text))
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(icon))
	C.windowMake(C.int(p), text, title, icon, C.int(Least.W), C.int(Least.H))
	return p, nil
}

func (p panel) run(script string) {
	text := C.CString(script)
	defer C.free(unsafe.Pointer(text))
	C.windowRun(C.int(p), text)
}

func (p panel) place(o Open, size Size, first bool) {
	at := Point{}
	if o.At != nil {
		at = *o.At
	} else {
		var w, h C.int
		C.windowFrame(&w, &h)
		size.W, size.H = size.W+int(w), size.H+int(h)
	}
	var free [4]C.int
	C.windowFree(C.bool(o.At != nil), C.int(at.X), C.int(at.Y), &free[0])
	r := Place(o.At, size, Rect{int(free[0]), int(free[1]), int(free[2]), int(free[3])}, Gap)
	if first {
		C.windowStyle(C.int(p), C.bool(o.At == nil))
	}
	C.windowPlace(C.int(p), C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H))
	if first {
		C.windowShow(C.int(p), C.bool(o.At != nil), C.bool(o.Front))
	}
}

func (p panel) front() { C.windowShow(C.int(p), false, true) }

func (p panel) hide() { C.windowHide(C.int(p)) }

func (p panel) end() { C.windowEnd(C.int(p)) }

// seen and minimize are only for the tests, which can't use C themselves.
func (p panel) seen() bool { return bool(C.windowSeen(C.int(p))) }

func (p panel) minimize() { C.windowMinimize(C.int(p)) }

func (p panel) noted() string { return C.GoString(C.windowNoted()) }
