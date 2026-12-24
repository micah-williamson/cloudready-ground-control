//go:build !linux

package window

import "errors"

// This is what the rest of the program uses, for systems that have no window yet. See linux.go.

type Window struct{}

var errNone = errors.New("Outpost has no window on this system")

func New(Config) *Window        { return &Window{} }
func (*Window) Show(State)      {}
func (*Window) Try() error      { return errNone }
func (*Window) Open(Open) error { return errNone }
func (*Window) Close()          {}
func (*Window) End()            {}
