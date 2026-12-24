package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"runtime"
)

func icon() []byte {
	m := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for i := range 48 * 48 {
		m.Set(i%48, i/48, color.NRGBA{0x2f, 0x6b, 0xff, 0xff})
	}
	var out bytes.Buffer
	png.Encode(&out, m)
	if runtime.GOOS != "windows" {
		return out.Bytes()
	}
	head := []byte{0, 0, 1, 0, 1, 0, 48, 48, 0, 0, 1, 0, 32, 0} // an .ico with one picture, which is the .png
	head = binary.LittleEndian.AppendUint32(head, uint32(out.Len()))
	return append(binary.LittleEndian.AppendUint32(head, 22), out.Bytes()...)
}
