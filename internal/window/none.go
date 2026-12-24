//go:build !linux

package window

import (
	"errors"
	"time"
)

// This is what the rest of the program uses, for systems that have no window yet. See linux.go.

type Times struct{ Start, Open, Idle time.Duration }

var Usual Times

type Config struct {
	Program, Version string
	Times            Times
	Environment      func() []string
	Act              func(Action)
	Shown            func(open bool)
	Lost             func(error)
	Log              func(string, ...any)
}

type Window struct{}

var errNone = errors.New("Outpost has no window on this system")

func Beside(string) string      { return "" }
func New(Config) *Window        { return &Window{} }
func (*Window) Show(State)      {}
func (*Window) Try() error      { return errNone }
func (*Window) Open(Open) error { return errNone }
func (*Window) Close()          {}
func (*Window) End()            {}
