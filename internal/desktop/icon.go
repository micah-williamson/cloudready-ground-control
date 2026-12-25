package desktop

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
)

// look is how the icon should be drawn.
type look struct {
	agents int  // the number in it. 0 is without one
	away   bool // gray: there is no connection
	light  bool // for a light taskbar
}

// digits are 3x5, so that no font is needed.
var digits = [10][5]string{
	{"###", "#.#", "#.#", "#.#", "###"}, {".#.", "##.", ".#.", ".#.", "###"},
	{"###", "..#", "###", "#..", "###"}, {"###", "..#", "###", "..#", "###"},
	{"#.#", "#.#", "###", "..#", "..#"}, {"###", "#..", "###", "..#", "###"},
	{"###", "#..", "###", "#.#", "###"}, {"###", "..#", "..#", "..#", "..#"},
	{"###", "#.#", "###", "#.#", "###"}, {"###", "#.#", "###", "..#", "###"},
}

// written says whether the number covers a point, which is given from its middle.
func written(n int, x, y float64) bool {
	unit, all := 2.0, []int{n}
	if n > 9 {
		unit, all = 1.5, []int{n / 10 % 10, n % 10}
	}
	column := int(math.Floor(x/unit + float64(4*len(all)-1)/2))
	row := int(math.Floor(y/unit + 2.5))
	if column < 0 || column >= 4*len(all) || column%4 == 3 || row < 0 || row >= 5 {
		return false
	}
	return digits[all[column/4]][row][column%4] == '#'
}

// at gives the colour at a point of the drawing, which is 24x24.
func (l look) at(x, y float64) color.NRGBA {
	line, badge := color.NRGBA{255, 255, 255, 255}, color.NRGBA{0x2f, 0x6b, 0xff, 255}
	if l.light {
		line = color.NRGBA{0x1a, 0x1a, 0x1a, 255}
	}
	if l.away {
		line, badge = color.NRGBA{0x8c, 0x8c, 0x8c, 255}, color.NRGBA{0x6e, 0x6e, 0x6e, 255}
	}
	if l.agents > 0 {
		const cx, cy, r = 16.5, 7.5, 7.5 // large, so that it can be read at 16 pixels
		if d := math.Hypot(x-cx, y-cy); d <= r {
			if written(l.agents, x-cx, y-cy) {
				return color.NRGBA{255, 255, 255, 255}
			}
			return badge
		} else if d <= r+1 {
			return color.NRGBA{}
		}
	}
	y -= 3
	const wide = 0.9
	// The head is a rounded rectangle from (3, 5.5) to (17, 15.5), with an antenna and two eyes.
	qx, qy := math.Abs(x-10)-(7-2.5), math.Abs(y-10.5)-(5-2.5)
	edge := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - 2.5
	upright := func(sx, from, to float64) bool { return math.Hypot(x-sx, y-math.Max(from, math.Min(to, y))) <= wide }
	if math.Abs(edge) <= wide || upright(10, 3, 5.5) || upright(7.5, 9.5, 11.5) || upright(12.5, 9.5, 11.5) {
		return line
	}
	return color.NRGBA{}
}

func (l look) draw(size int) *image.NRGBA {
	const samples = 6 // each way, for soft edges
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for py := range size {
		for px := range size {
			var r, g, b, a int
			for i := range samples * samples {
				c := l.at((float64(px)+(float64(i%samples)+.5)/samples)*24/float64(size), (float64(py)+(float64(i/samples)+.5)/samples)*24/float64(size))
				if c.A > 0 {
					r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+1
				}
			}
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a * 255 / (samples * samples))})
			}
		}
	}
	return img
}

func (l look) png(size int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, l.draw(size)); err != nil {
		panic(err) // only when the picture has no size
	}
	return b.Bytes()
}

// AppIcon is Outpost among the apps of the system: the same drawing on a blue ground, because nobody knows what is behind it there.
func AppIcon(size int) []byte {
	const samples = 4
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for py := range size {
		for px := range size {
			var r, g, b, a int
			for i := range samples * samples {
				x, y := (float64(px)+(float64(i%samples)+.5)/samples)*24/float64(size), (float64(py)+(float64(i/samples)+.5)/samples)*24/float64(size)
				if math.Hypot(math.Max(math.Abs(x-12)-6, 0), math.Max(math.Abs(y-12)-6, 0)) > 5 {
					continue
				}
				c := color.NRGBA{0x2f, 0x6b, 0xff, 255}
				if line := (look{}).at((x-12)*1.35+10, (y-12)*1.35+12.25); line.A > 0 {
					c = line
				}
				r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+1
			}
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a * 255 / (samples * samples))})
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// template is for the menu bar of a Mac, which only takes the shape and colours it by itself. So gray is half transparent.
func (l look) template(size int) []byte {
	img := look{light: true}.draw(size)
	if l.away {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] /= 2
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// ico has a few sizes for Windows, as PNGs.
func (l look) ico() []byte {
	sizes := []int{16, 20, 24, 32, 48}
	head := binary.LittleEndian.AppendUint16(nil, 0)
	head = binary.LittleEndian.AppendUint16(head, 1)
	head = binary.LittleEndian.AppendUint16(head, uint16(len(sizes)))
	var body []byte
	for _, size := range sizes {
		p := l.png(size)
		head = append(head, byte(size), byte(size), 0, 0, 1, 0, 32, 0)
		head = binary.LittleEndian.AppendUint32(head, uint32(len(p)))
		head = binary.LittleEndian.AppendUint32(head, uint32(6+16*len(sizes)+len(body)))
		body = append(body, p...)
	}
	return append(head, body...)
}
