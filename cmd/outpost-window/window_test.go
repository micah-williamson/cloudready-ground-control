//go:build linux

package main

import (
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/window"
)

func TestBeside(t *testing.T) {
	size := window.Size{W: 400, H: 500}
	at := func(x, y int) *window.Point { return &window.Point{X: x, Y: y} }
	for name, one := range map[string]struct {
		at   *window.Point
		size window.Size
		free rect
		want rect
	}{
		"a panel at the bottom":   {at(1196, 760), size, rect{0, 0, 1280, 760}, rect{872, 252, 400, 500}},
		"in the middle of it":     {at(600, 760), size, rect{0, 0, 1280, 760}, rect{400, 252, 400, 500}},
		"on top":                  {at(1196, 40), size, rect{0, 40, 1280, 760}, rect{872, 48, 400, 500}},
		"at the left":             {at(40, 716), size, rect{40, 0, 1240, 800}, rect{48, 292, 400, 500}},
		"at the right":            {at(1240, 100), size, rect{0, 0, 1240, 800}, rect{832, 8, 400, 500}},
		"the screen at the right": {at(2200, 690), size, rect{1280, 0, 1000, 700}, rect{1872, 182, 400, 500}},
		"above the first screen":  {at(-1000, -40), size, rect{-1280, -1024, 1280, 984}, rect{-1200, -548, 400, 500}},
		"no place at all":         {at(0, 0), size, rect{0, 0, 1280, 760}, rect{8, 8, 400, 500}},
		"far outside":             {at(9999, 9999), size, rect{0, 0, 1280, 760}, rect{872, 252, 400, 500}},
		"higher than the screen":  {at(600, 360), window.Size{W: 400, H: 900}, rect{0, 0, 640, 360}, rect{232, 8, 400, 344}},
		"a question by itself":    {nil, size, rect{0, 0, 1280, 760}, rect{440, 130, 400, 500}},
	} {
		if got := beside(one.at, one.size, one.free); got != one.want {
			t.Errorf("%s: %v, not %v", name, got, one.want)
		}
	}
}

func TestIsDark(t *testing.T) {
	for _, one := range []struct {
		says  uint32
		theme string
		own   bool
		want  bool
	}{
		{noPreference, "Mint-Y", false, false}, {noPreference, "Mint-Y-Dark", false, true}, {noPreference, "Adwaita", true, true},
		{preferDark, "Mint-Y", false, true}, {preferLight, "Mint-Y-Dark", true, false},
	} {
		if got := isDark(one.says, one.theme, one.own); got != one.want {
			t.Errorf("%+v", one)
		}
	}
}
