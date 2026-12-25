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

// Window is the window of Outpost, for the rest of the program. It is in the web view of macOS, and on the main thread, which systray.Run has.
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

// heard is what the window that is there now tells. Only the main thread uses it.
var heard hears

//export outpostSaid
func outpostSaid(text *C.char) { heard.said(C.GoString(text)) }

//export outpostHappened
func outpostHappened(what C.int) {
	switch what {
	case C.windowLeft:
		heard.left()
	case C.windowClose:
		heard.close()
	case C.windowMoved:
		heard.moved()
	case C.windowFailed:
		heard.failed(errors.New("the web view ended"))
	}
}

// panel is the view. There is one at a time, in webkit_darwin.m.
type panel struct{}

func open(_ Config, html string, h hears) (view, error) {
	heard = h
	text := C.CString(html)
	defer C.free(unsafe.Pointer(text))
	C.windowMake(text)
	return panel{}, nil
}

func (panel) run(script string) {
	text := C.CString(script)
	defer C.free(unsafe.Pointer(text))
	C.windowRun(text)
}

func (panel) place(o Open, size Size, first bool) {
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
		C.windowStyle(C.bool(o.At == nil))
	}
	C.windowPlace(C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H))
	if first {
		C.windowShow(C.bool(o.At != nil), C.bool(o.Front))
	}
}

func (panel) hide() { C.windowHide() }

func (panel) end() { C.windowEnd() }
