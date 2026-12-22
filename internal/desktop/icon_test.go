package desktop

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
)

func has(l look, size int, want color.NRGBA) bool {
	img := l.draw(size)
	for y := range size {
		for x := range size {
			if img.NRGBAAt(x, y) == want {
				return true
			}
		}
	}
	return false
}

func TestIcon(t *testing.T) {
	blue, white, dark := color.NRGBA{0x2f, 0x6b, 0xff, 255}, color.NRGBA{255, 255, 255, 255}, color.NRGBA{0x1a, 0x1a, 0x1a, 255}
	for what, ok := range map[string]bool{
		"no number without agents": !has(look{}, 48, blue) && has(look{}, 48, white),
		"a blue number":            has(look{agents: 3}, 48, blue),
		"gray without connection":  !has(look{agents: 3, away: true}, 48, blue),
		"dark on a light taskbar":  has(look{light: true}, 48, dark) && !has(look{light: true}, 48, white),
	} {
		if !ok {
			t.Error(what)
		}
	}
	seen := map[string]int{}
	for n := range 51 {
		picture := string(look{agents: n}.png(24))
		if before, ok := seen[picture]; ok {
			t.Errorf("%d looks like %d", n, before)
		}
		seen[picture] = n
	}
}

func TestIco(t *testing.T) {
	data := look{agents: 12}.ico()
	if !bytes.HasPrefix(data, []byte{0, 0, 1, 0, 5, 0, 16, 16}) {
		t.Fatalf("% x", data[:8])
	}
	at := int(data[6+12]) | int(data[6+13])<<8
	if img, err := png.Decode(bytes.NewReader(data[at:])); err != nil || img.Bounds().Dx() != 16 {
		t.Error(err)
	}
	if _, err := png.Decode(bytes.NewReader(look{away: true}.template(36))); err != nil {
		t.Error(err)
	}
}
