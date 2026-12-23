//go:build linux || windows

package sandbox

import (
	"bytes"
	"io"
)

// marker passes on what is written to it, without a mark that it looks for. So it is known that all from before the mark has arrived,
// also when others go on writing to the same pipe.
type marker struct {
	to   io.Writer
	mark []byte
	held []byte        // Can be the start of the mark
	seen chan struct{} // Closed when the mark has come
}

func (m *marker) Write(p []byte) (int, error) {
	if m.mark == nil {
		return m.to.Write(p)
	}
	data := append(m.held, p...)
	m.held = nil
	if before, after, ok := bytes.Cut(data, m.mark); ok {
		m.mark = nil
		_, err := m.to.Write(before)
		close(m.seen)
		if err == nil && len(after) > 0 {
			_, err = m.to.Write(after)
		}
		return len(p), err
	}
	for n := min(len(data), len(m.mark)-1); n > 0; n-- {
		if bytes.HasPrefix(m.mark, data[len(data)-n:]) {
			data, m.held = data[:len(data)-n], bytes.Clone(data[len(data)-n:])
			break
		}
	}
	_, err := m.to.Write(data)
	return len(p), err
}

// Close passes on what is left.
func (m *marker) Close() error {
	_, err := m.to.Write(m.held)
	m.held = nil
	return err
}
