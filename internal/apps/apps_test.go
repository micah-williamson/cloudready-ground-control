package apps

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func pretend(size int) []byte { return bytes.Repeat([]byte{byte(size)}, size) }

func TestIcons(t *testing.T) {
	b := ico(pretend)
	if n := int(binary.LittleEndian.Uint16(b[4:])); n != 6 {
		t.Fatal(n)
	}
	end := 6 + 6*16
	for i, size := range []int{16, 24, 32, 48, 64, 256} {
		one := b[6+16*i:]
		long, at := int(binary.LittleEndian.Uint32(one[8:])), int(binary.LittleEndian.Uint32(one[12:]))
		if one[0] != byte(size) || at != end || !bytes.Equal(b[at:at+long], pretend(size)) {
			t.Errorf("%d is at %d with %d bytes", size, at, long)
		}
		end += long
	}
	if end != len(b) {
		t.Error("something is left at the end")
	}
	b = icns(pretend)
	if string(b[:4]) != "icns" || int(binary.BigEndian.Uint32(b[4:])) != len(b) {
		t.Fatal("not the length of the file")
	}
	var kinds string
	for rest := b[8:]; len(rest) > 0; rest = rest[binary.BigEndian.Uint32(rest[4:]):] {
		kinds += string(rest[:4])
	}
	if kinds != "ic07ic08ic09ic10" {
		t.Error(kinds)
	}
}

func TestTexts(t *testing.T) {
	d := xml.NewDecoder(strings.NewReader(info))
	for {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	// A folder can't bring in another command, nor another line
	got := opener("/Users/sam/it's $(touch x)/outpost")
	if !strings.HasSuffix(got, `'/Users/sam/it'\''s $(touch x)/outpost' open`+"\n") && !strings.Contains(got, `it'"'"'s`) {
		t.Error(got)
	}
	if got := entry("/home/sam/a\nExec=evil/outpost", "/x"); strings.Contains(got, "\nExec=evil") {
		t.Error(got)
	}
}
