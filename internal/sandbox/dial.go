package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"time"
)

// ErrNotItsPort says that a port isn't one of the agent.
var ErrNotItsPort = errors.New("this isn't a port of this agent")

// Dial connects to a server of the agent, for a window that shows its page. It only takes the ports of Ports. On Linux it goes
// through the door that was opened before the first command ran.
func (b *box) Dial(ctx context.Context, port int) (net.Conn, error) {
	b.mu.Lock()
	its, d := slices.Contains(b.ports, port), b.door
	b.mu.Unlock()
	switch {
	case !its:
		return nil, ErrNotItsPort
	case d != nil:
		return d.dial(port)
	}
	if address := b.Limits().Address; address != "" {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(port)))
	}
	return Localhost(ctx, port)
}

// Localhost connects to a server on this computer. Many only answer on one of its two addresses.
func Localhost(ctx context.Context, port int) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	c, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		if second, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("::1", strconv.Itoa(port))); err == nil {
			return second, nil
		}
	}
	return c, err
}

// givePorts chooses the ports of the agent, and tells it.
func (b *box) givePorts() (err error) {
	if b.config.Ports == 0 {
		return nil
	}
	if b.ports, err = takePorts(b.config.Ports); err == nil {
		b.env = append(b.env, fmt.Sprintf("GROUND_CONTROL_PORTS=%d-%d", b.ports[0], b.ports[len(b.ports)-1]))
	}
	return err
}
