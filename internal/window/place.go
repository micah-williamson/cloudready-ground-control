package window

// Rect is a part of the screen, with y from the top.
type Rect struct{ X, Y, W, H int }

// Gap is between the window and the panel with the icon, and the edges of the screen, on a screen without a scale.
const Gap = 8

// Least is how small the person can make the window of the settings, in pixels of the page.
var Least = Size{W: 420, H: 360}

// Titles are what stands in the title bars, and in the list of the windows that are open.
var Titles = map[Which]string{Small: "CloudReady Outpost", Apart: "Outpost settings"}

// Place gives the place of a window of this size: at the icon, on the side where there is room, and completely in the part of the screen that is free.
// What is higher than that gets a scroll bar. Without an icon it is in the middle.
func Place(at *Point, size Size, free Rect, gap int) Rect {
	r := Rect{W: min(size.W, free.W-2*gap), H: min(size.H, free.H-2*gap)}
	if at == nil {
		r.X, r.Y = free.X+(free.W-r.W)/2, free.Y+(free.H-r.H)/2
		return r
	}
	left, right := at.X <= free.X, at.X >= free.X+free.W
	above, below := at.Y <= free.Y, at.Y >= free.Y+free.H
	r.X = at.X - r.W/2
	switch {
	case above || below || !left && !right: // the panel is on top or at the bottom, or it isn't known where
		r.Y = at.Y + gap
		if at.Y > free.Y+free.H/2 {
			r.Y = at.Y - gap - r.H
		}
	case left:
		r.X, r.Y = at.X+gap, at.Y-r.H/2
	default:
		r.X, r.Y = at.X-gap-r.W, at.Y-r.H/2
	}
	r.X = min(max(r.X, free.X+gap), free.X+free.W-gap-r.W)
	r.Y = min(max(r.Y, free.Y+gap), free.Y+free.H-gap-r.H)
	return r
}
