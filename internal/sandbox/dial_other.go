//go:build !linux

package sandbox

import (
	"errors"
	"net"
)

// door is only needed where a box has a localhost of its own.
type door struct{}

func (*door) dial(int) (net.Conn, error) { return nil, errors.New("there is no door") }
func (*door) Close() error               { return nil }
