// Package local is how a command such as "ground-control status" talks with the Ground Control that runs. It is a socket in the folder of the settings,
// which only the person can open, and not a port. Whoever gets at it could also change the settings, so it has to be closed for agents too.
package local

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/control"
)

// What a command can ask for.
const (
	Look   = "look"
	Reload = "reload"
	Decide = "decide"
	Quit   = "quit"
)

type asks struct {
	Do    string `json:"do"`
	Start string `json:"start"`
	Yes   bool   `json:"yes"`
}

// Said is the answer.
type Said struct {
	State control.State `json:"state"`
	// Done says that a chat still waited for the decision.
	Done bool `json:"done"`
	// NoIcon says why there is no icon in the taskbar. It is empty when there is one.
	NoIcon string `json:"noIcon"`
}

// ErrNotRunning says that there is no Ground Control to talk with.
var ErrNotRunning = errors.New("Ground Control isn't running")

const patience = 5 * time.Second

// Serve answers until ctx ends. Only one Ground Control can do that, so it needs the lock before.
func Serve(ctx context.Context, path string, c *control.Control, noIcon func() string, quit func()) error {
	os.Remove(path) // left behind by one that crashed
	socket, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" { // there the folder is what is closed
		if err := os.Chmod(path, 0o600); err != nil {
			socket.Close()
			return err
		}
	}
	context.AfterFunc(ctx, func() { socket.Close() })
	go func() {
		for {
			line, err := socket.Accept()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(time.Second / 10)
				continue
			}
			go serve(line, c, noIcon, quit)
		}
	}()
	return nil
}

func serve(line net.Conn, c *control.Control, noIcon func() string, quit func()) {
	defer line.Close()
	line.SetDeadline(time.Now().Add(patience))
	var asked asks
	if json.UnmarshalRead(io.LimitReader(line, 4096), &asked, json.RejectUnknownMembers(true)) != nil {
		return
	}
	var said Said
	switch asked.Do {
	case Look:
	case Reload:
		c.Reload()
	case Decide:
		said.Done = c.Decide(asked.Start, asked.Yes)
	case Quit:
		defer quit()
	default:
		return
	}
	if asked.Do == Look {
		said.NoIcon = noIcon()
	}
	said.State = c.Look()
	json.MarshalWrite(line, said)
}

// Ask asks the one that runs. start and yes are only for Decide.
func Ask(path, do, start string, yes bool) (Said, error) {
	var said Said
	line, err := net.DialTimeout("unix", path, patience)
	if err != nil {
		return said, ErrNotRunning
	}
	defer line.Close()
	line.SetDeadline(time.Now().Add(patience))
	if err := json.MarshalWrite(line, asks{do, start, yes}); err != nil {
		return said, err
	}
	if half, ok := line.(*net.UnixConn); ok {
		half.CloseWrite() // says that this was all
	}
	return said, json.UnmarshalRead(line, &said)
}
