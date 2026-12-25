//go:build linux

package main

import (
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// both is the two windows. That of the settings is made when it opens for the first time, and both stay until the program ends.
type both struct {
	tell   func(window.Event)
	x11    bool
	frames map[window.Which]*frame
	state  *window.State // the newest one
	dark   bool
	failed error
}

func newBoth(tell func(window.Event)) (*both, error) {
	gSetProgram("cloudready-outpost") // the desktop puts the windows to the icon of Outpost by this
	if !gInitCheck(0, 0) {
		return nil, errNoScreen
	}
	b := &both{tell: tell, x11: gTypeName(displayDefault()) == "GdkX11Display" && serverTime != nil, frames: map[window.Which]*frame{}}
	b.follow()
	_, err := b.frame(window.Small)
	return b, err
}

func (b *both) frame(in window.Which) (*frame, error) {
	if f := b.frames[in]; f != nil {
		return f, nil
	}
	f, err := newFrame(b, in)
	if err != nil {
		return nil, err
	}
	b.frames[in] = f
	return f, nil
}

func (b *both) fail(err error) { b.failed = err; gMainQuit() }

func (b *both) do(o window.Order) {
	switch {
	case o.State != nil:
		b.state = o.State
		for _, f := range b.frames {
			f.push()
		}
	case o.Close:
		if f := b.frames[o.In]; f != nil {
			f.close()
		}
	default:
		f, err := b.frame(o.Open.In())
		if err != nil {
			b.fail(err)
			return
		}
		f.opens(o.Open)
	}
}
