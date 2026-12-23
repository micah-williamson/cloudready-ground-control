//go:build linux || windows

package sandbox

import (
	"bytes"
	"slices"
	"testing"
)

func TestMarker(t *testing.T) {
	text := []byte("one MAR MARMARK two MARK three")
	for size := 1; size <= len(text); size++ {
		var out bytes.Buffer
		m := &marker{to: &out, mark: []byte("MARK"), seen: make(chan struct{})}
		for part := range slices.Chunk(text, size) {
			m.Write(part)
		}
		<-m.seen
		if out.String() != "one MAR MAR two MARK three" {
			t.Errorf("in parts of %d: %q", size, out.String())
		}
	}
	var out bytes.Buffer
	m := &marker{to: &out, mark: []byte("MARK"), seen: make(chan struct{})}
	m.Write([]byte("ends in MAR"))
	m.Close()
	if out.String() != "ends in MAR" {
		t.Errorf("%q", out.String())
	}
}
