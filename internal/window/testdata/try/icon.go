package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

func icon() []byte {
	m := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for i := range 48 * 48 {
		m.Set(i%48, i/48, color.NRGBA{0x2f, 0x6b, 0xff, 0xff})
	}
	var out bytes.Buffer
	png.Encode(&out, m)
	return out.Bytes()
}
