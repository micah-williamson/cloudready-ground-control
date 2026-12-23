package browser

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// A program that can use an X screen without limits sees all windows, reads what is typed in them, and can type into them itself. So the browser never
// gets the real socket, and no key for it: it gets one of Ground Control, which signs each connection in as "untrusted". The X server has that for
// programs from elsewhere (the SECURITY extension, also used by "ssh -X"). Such a program only gets at its own windows.
//
// check makes sure that the X server does that, each time before a window opens.

const cookieName = "MIT-MAGIC-COOKIE-1"

type xScreen struct {
	socket  string
	cookie  []byte
	display string
	env     []string

	mu  sync.Mutex
	ids []ids
}

// ids are the numbers that windows of one connection have.
type ids struct{ base, mask uint32 }

var xDisplay = regexp.MustCompile(`^(?:unix|unix/)?:([0-9]{1,5})(?:\.[0-9]+)?$`)

// newX asks the X server for a key of an untrusted program. The key ends a minute after the last window that used it.
func newX(ctx context.Context, dir string, env []string) (*xScreen, error) {
	display := value(env, "DISPLAY")
	m := xDisplay.FindStringSubmatch(display)
	if m == nil {
		return nil, Problem("the screen isn't one of this computer")
	}
	x := &xScreen{socket: "/tmp/.X11-unix/X" + m[1], display: display, env: env}
	file := filepath.Join(dir, "x-key")
	made := exec.CommandContext(ctx, "xauth", "-f", file, "generate", display, ".", "untrusted", "timeout", "60")
	made.Env = env
	said, err := made.CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, Problem("xauth is missing, which gives the window its own access to the screen")
	}
	// It also ends without an error when it failed
	listed := exec.CommandContext(ctx, "xauth", "-f", file, "list")
	listed.Env = env
	key, listErr := listed.Output()
	os.Remove(file)
	fields := strings.Fields(string(key))
	if err != nil || listErr != nil || len(fields) != 3 || fields[1] != cookieName {
		return nil, fmt.Errorf("the X server gave no key for a window: %.300q", said)
	}
	if x.cookie, err = hex.DecodeString(fields[2]); err != nil {
		return nil, err
	}
	return x, x.check()
}

func value(env []string, name string) (found string) {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, name+"="); ok {
			found = v
		}
	}
	return found
}

func padded(n int) int { return (n + 3) &^ 3 }

// signIn is the start of a connection, with a key.
func signIn(order binary.ByteOrder, first byte, version, key []byte) []byte {
	name := cookieName
	if len(key) == 0 {
		name = ""
	}
	b := append([]byte{first, 0}, version...)
	b = append(b, make([]byte, 6)...)
	order.PutUint16(b[6:], uint16(len(name)))
	order.PutUint16(b[8:], uint16(len(key)))
	b = filled(append(b, name...))
	return filled(append(b, key...))
}

func filled(b []byte) []byte { return append(b, make([]byte, padded(len(b))-len(b))...) }

// welcome reads what the X server says first. Only when it starts with 1, it took the key.
func welcome(from io.Reader, order binary.ByteOrder) (all []byte, err error) {
	all = make([]byte, 8)
	if _, err := io.ReadFull(from, all); err != nil {
		return nil, err
	}
	all = append(all, make([]byte, 4*int(order.Uint16(all[6:])))...)
	if _, err := io.ReadFull(from, all[8:]); err != nil {
		return nil, err
	}
	return all, nil
}

// connect passes one connection of the browser on. What the browser signs in with is thrown away.
func (x *xScreen) connect(here net.Conn) {
	defer here.Close()
	here.SetDeadline(time.Now().Add(patient))
	head := make([]byte, 12)
	if _, err := io.ReadFull(here, head); err != nil {
		return
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch head[0] {
	case 'l':
	case 'B':
		order = binary.BigEndian
	default:
		return
	}
	own := padded(int(order.Uint16(head[6:]))) + padded(int(order.Uint16(head[8:])))
	if _, err := io.CopyN(io.Discard, here, int64(own)); err != nil {
		return
	}
	here.SetDeadline(time.Time{})
	there, err := net.Dial("unix", x.socket)
	if err != nil {
		return
	}
	defer there.Close()
	if _, err := there.Write(signIn(order, head[0], head[2:6], x.cookie)); err != nil {
		return
	}
	hello, err := welcome(there, order)
	if err != nil {
		return
	}
	if hello[0] == 1 && len(hello) >= 20 {
		x.mu.Lock()
		x.ids = append(x.ids, ids{order.Uint32(hello[12:]), order.Uint32(hello[16:])})
		x.mu.Unlock()
	}
	if _, err := here.Write(hello); err != nil {
		return
	}
	join(here, here, there)
}

// client talks to the X server itself.
type client struct {
	net.Conn
	root uint32
}

var little = binary.LittleEndian

func (x *xScreen) dial(key []byte) (*client, error) {
	c, err := net.Dial("unix", x.socket)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(patient))
	fail := func(err error) (*client, error) { c.Close(); return nil, err }
	if _, err := c.Write(signIn(little, 'l', []byte{11, 0, 0, 0}, key)); err != nil {
		return fail(err)
	}
	hello, err := welcome(c, little)
	if err != nil {
		return fail(err)
	}
	if hello[0] != 1 {
		return fail(fmt.Errorf("the X server refused the key: %.100q", bytes.TrimRight(hello[8:], "\x00")))
	}
	if len(hello) < 40 {
		return fail(errX)
	}
	at := 40 + padded(int(little.Uint16(hello[24:]))) + 8*int(hello[29])
	if len(hello) < at+4 {
		return fail(errX)
	}
	return &client{c, little.Uint32(hello[at:])}, nil
}

var errX = errors.New("the X server said something else than expected")

// request sends one, and reads the reply when there is one.
func (c *client) request(code, detail byte, body []byte, replies bool) ([]byte, error) {
	b := append([]byte{code, detail, 0, 0}, filled(body)...)
	little.PutUint16(b[2:], uint16(len(b)/4))
	if _, err := c.Write(b); err != nil || !replies {
		return nil, err
	}
	for {
		reply := make([]byte, 32)
		if _, err := io.ReadFull(c, reply); err != nil {
			return nil, err
		}
		switch reply[0] {
		case 0:
			return nil, fmt.Errorf("the X server refused a request: error %d", reply[1])
		case 1:
			more := little.Uint32(reply[4:])
			if more > 1<<18 {
				return nil, errX
			}
			reply = append(reply, make([]byte, 4*more)...)
			_, err := io.ReadFull(c, reply[32:])
			return reply, err
		}
	}
}

func numbers(all ...uint32) (b []byte) {
	for _, n := range all {
		b = little.AppendUint32(b, n)
	}
	return b
}

func named(name string) []byte {
	return append(little.AppendUint16(nil, uint16(len(name))), append([]byte{0, 0}, name...)...)
}

// check signs in like the browser, and looks whether the X server limits what it can do.
func (x *xScreen) check() error {
	c, err := x.dial(x.cookie)
	if err != nil {
		return err
	}
	defer c.Close()
	// With XTEST, a program can type into other windows
	for _, extension := range []string{"XTEST", "XInputExtension"} {
		reply, err := c.request(98, 0, named(extension), true)
		if err != nil {
			return err
		}
		if reply[8] != 0 {
			return Problem("the X server doesn't limit what the window can do to other windows")
		}
	}
	return nil
}

// raise brings the window in front of the others, which the browser can't do by itself. With `use`, the window also gets the keyboard. Ground Control
// asks for this with the key of the person, and only for windows that came through connect.
func (x *xScreen) raise(use bool) (there bool, err error) {
	ctx, done := context.WithTimeout(context.Background(), patient)
	defer done()
	listed := exec.CommandContext(ctx, "xauth", "list", x.display)
	listed.Env = x.env
	said, _ := listed.Output() // without a key, the X server may know the person anyway
	var key []byte
	for line := range strings.Lines(string(said)) {
		if f := strings.Fields(line); len(f) == 3 && f[1] == cookieName {
			key, _ = hex.DecodeString(f[2])
			break
		}
	}
	c, err := x.dial(key)
	if err != nil {
		return false, err
	}
	defer c.Close()
	atom := func(name string) uint32 {
		reply, err := c.request(16, 0, named(name), true)
		if err != nil {
			return 0
		}
		return little.Uint32(reply[8:])
	}
	const anyWindow, most, above, person = 33, 10_000, 0, 2
	list, err := c.request(20, 0, numbers(c.root, atom("_NET_CLIENT_LIST"), anyWindow, 0, most), true)
	if err != nil {
		return false, err
	}
	what, with := atom("_NET_RESTACK_WINDOW"), numbers(person, 0, above, 0, 0)
	if use {
		what, with = atom("_NET_ACTIVE_WINDOW"), numbers(person, 0, 0, 0, 0)
	}
	for ; len(list) >= 36; list = list[4:] {
		window := little.Uint32(list[32:])
		if !x.its(window) {
			continue
		}
		there = true
		event := append([]byte{33, 32, 0, 0}, append(numbers(window, what), with...)...)
		if _, err := c.request(25, 0, append(numbers(c.root, 1<<20|1<<19), event...), false); err != nil {
			return there, err
		}
	}
	_, err = c.request(43, 0, nil, true) // so that all of it has arrived
	return there, err
}

func (x *xScreen) its(window uint32) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return slices.ContainsFunc(x.ids, func(i ids) bool { return window&^i.mask == i.base })
}
