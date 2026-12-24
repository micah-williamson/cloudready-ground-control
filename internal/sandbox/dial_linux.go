package sandbox

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// A box has a localhost of its own, and mostly nothing outside of it reaches that. For the window that shows a page of the
// agent there is a door: a socket on which sandbox-hold hears the number of a port, connects to it in the box, and hands the connection out.
//
// sandbox-hold comes to that socket before the first command runs. Then it is closed, so nothing else in the box can take its place.

const (
	doorWay  = "/run/cloudready-outpost-door"
	doorWait = 5 * time.Second
)

type door struct {
	listener net.Listener
	mu       sync.Mutex
	inside   *net.UnixConn // nil until sandbox-hold is there, and after something went wrong
}

func newDoor(file string) (*door, error) {
	l, err := Listen(file)
	if err != nil {
		return nil, err
	}
	d := &door{listener: l}
	d.mu.Lock() // dial waits for it
	go func() {
		defer d.mu.Unlock()
		defer l.Close()
		if c, err := l.Accept(); err == nil {
			l.Close()
			if _, err := c.Write([]byte{1}); err == nil {
				d.inside = c.(*net.UnixConn)
			}
		}
	}()
	return d, nil
}

func (d *door) Close() error {
	d.listener.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.shut()
	return nil
}

func (d *door) shut() {
	if d.inside != nil {
		d.inside.Close()
		d.inside = nil
	}
}

func (d *door) dial(port int) (net.Conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inside == nil {
		return nil, errors.New("the box of the agent can't be reached")
	}
	d.inside.SetDeadline(time.Now().Add(3 * doorWait))
	var said [1]byte
	control := make([]byte, 64)
	_, err := d.inside.Write(binary.BigEndian.AppendUint16(nil, uint16(port)))
	n, length := 0, 0
	if err == nil {
		n, length, _, _, err = d.inside.ReadMsgUnix(said[:], control)
	}
	if err != nil || n != 1 {
		d.shut() // the next answer would be for this question
		return nil, errors.New("the box of the agent doesn't answer")
	}
	files := received(control[:length])
	if said[0] != 1 || len(files) != 1 {
		for _, f := range files {
			f.Close()
		}
		return nil, errors.New("nothing answers there")
	}
	defer files[0].Close()
	return net.FileConn(files[0])
}

// received gives the files that came with a message.
func received(control []byte) (files []*os.File) {
	messages, err := syscall.ParseSocketControlMessage(control)
	if err != nil {
		return nil
	}
	for _, m := range messages {
		numbers, err := syscall.ParseUnixRights(&m)
		if err != nil {
			continue
		}
		for _, n := range numbers {
			syscall.CloseOnExec(n)
			files = append(files, os.NewFile(uintptr(n), "received"))
		}
	}
	return files
}

// holdDoor is the other side, in the box.
func holdDoor() error {
	c, err := net.Dial("unix", doorWay)
	if err != nil {
		return err
	}
	outside := c.(*net.UnixConn)
	if _, err := outside.Read(make([]byte, 1)); err != nil {
		return err
	}
	go func() {
		defer outside.Close()
		port := make([]byte, 2)
		for {
			if n, err := outside.Read(port); err != nil || n != 2 {
				return
			}
			if handOut(outside, int(binary.BigEndian.Uint16(port))) != nil {
				return
			}
		}
	}()
	return nil
}

func handOut(to *net.UnixConn, port int) error {
	ctx, done := context.WithTimeout(context.Background(), doorWait)
	defer done()
	c, err := Localhost(ctx, port)
	if err != nil {
		_, err = to.Write([]byte{0})
		return err
	}
	defer c.Close()
	f, err := c.(*net.TCPConn).File()
	if err != nil {
		_, err = to.Write([]byte{0})
		return err
	}
	defer f.Close()
	_, _, err = to.WriteMsgUnix([]byte{1}, syscall.UnixRights(int(f.Fd())), nil)
	return err
}

// openDoor gives the box its door. Also when its ports are open on this computer: there, a connection only says that the box has the port, and not that
// a server answers.
func (b *box) openDoor() (outer, inner []mount, err error) {
	if b.config.Ports == 0 {
		return nil, nil, nil
	}
	file := filepath.Join(b.Dir, filepath.Base(doorWay))
	d, err := newDoor(file)
	if err != nil {
		return nil, nil, err
	}
	b.door = d
	return []mount{{"--ro-bind", file, doorWay}}, []mount{{"--ro-bind", doorWay, doorWay}}, nil
}
