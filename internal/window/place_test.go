package window

import "testing"

func TestPlace(t *testing.T) {
	size := Size{W: 400, H: 500}
	at := func(x, y int) *Point { return &Point{X: x, Y: y} }
	for name, one := range map[string]struct {
		at   *Point
		size Size
		free Rect
		want Rect
	}{
		"a panel at the bottom":   {at(1196, 760), size, Rect{0, 0, 1280, 760}, Rect{872, 252, 400, 500}},
		"in the middle of it":     {at(600, 760), size, Rect{0, 0, 1280, 760}, Rect{400, 252, 400, 500}},
		"on top":                  {at(1196, 40), size, Rect{0, 40, 1280, 760}, Rect{872, 48, 400, 500}},
		"at the left":             {at(40, 716), size, Rect{40, 0, 1240, 800}, Rect{48, 292, 400, 500}},
		"at the right":            {at(1240, 100), size, Rect{0, 0, 1240, 800}, Rect{832, 8, 400, 500}},
		"the screen at the right": {at(2200, 690), size, Rect{1280, 0, 1000, 700}, Rect{1872, 182, 400, 500}},
		"above the first screen":  {at(-1000, -40), size, Rect{-1280, -1024, 1280, 984}, Rect{-1200, -548, 400, 500}},
		"no place at all":         {at(0, 0), size, Rect{0, 0, 1280, 760}, Rect{8, 8, 400, 500}},
		"far outside":             {at(9999, 9999), size, Rect{0, 0, 1280, 760}, Rect{872, 252, 400, 500}},
		"higher than the screen":  {at(600, 360), Size{W: 400, H: 900}, Rect{0, 0, 640, 360}, Rect{232, 8, 400, 344}},
		"a question by itself":    {nil, size, Rect{0, 0, 1280, 760}, Rect{440, 130, 400, 500}},
	} {
		if got := Place(one.at, one.size, one.free, Gap); got != one.want {
			t.Errorf("%s: %v, not %v", name, got, one.want)
		}
	}
}
