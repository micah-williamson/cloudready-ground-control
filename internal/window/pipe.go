package window

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Order is what the program tells the window. It has exactly one of these.
type Order struct {
	State *State `json:"state,omitempty"`
	Open  *Open  `json:"open,omitempty"`
	Close bool   `json:"close,omitempty"`
}

// Open says where the window opens, and with what.
type Open struct {
	// At is where the icon was pressed. Without it, the window opens in the middle of the screen, has a frame, and stays when something else is pressed.
	At *Point `json:"at,omitempty"`
	// Toggle says that the window closes when it is open already.
	Toggle bool `json:"toggle,omitempty"`
	// Settings opens the settings, and Limit does that at the agent limit.
	Settings bool `json:"settings,omitempty"`
	Limit    bool `json:"limit,omitempty"`
	// Ask is the ID of one of the Asks, which the window opens at.
	Ask string `json:"ask,omitempty"`
	// Front says that the person wants to see it now, so it comes before all others and gets the keyboard. One that opens by itself doesn't.
	Front bool `json:"front,omitempty"`
	// Token is what the desktop gave to what the person pressed. On Linux, some only let a window come to the front with that.
	Token string `json:"token,omitempty"`
}

// Point is a place on the screen, as the desktop gave it.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Event is what the window tells the program. It has exactly one of these.
type Event struct {
	// Hello is the first one: it can open now.
	Hello *Hello `json:"hello,omitempty"`
	// Act is something that was pressed.
	Act *Action `json:"act,omitempty"`
	// Open says that it is open now, or closed.
	Open *bool `json:"open,omitempty"`
}

// Hello has the version of the window, which has to be that of the program.
type Hello struct {
	Version string `json:"version"`
}

// Said is what the page tells what holds it. It has exactly one of these.
type Said struct {
	// Ready says that the page can show something.
	Ready bool `json:"ready,omitempty"`
	// Size is what its content needs.
	Size *Size `json:"size,omitempty"`
	// Close is Escape.
	Close bool    `json:"close,omitempty"`
	Act   *Action `json:"act,omitempty"`
}

// Size is in pixels of the page.
type Size struct {
	W int `json:"w"`
	H int `json:"h"`
}

// longest is how many bytes one message can have.
const longest = 1 << 20

func count(all ...bool) (n int) {
	for _, one := range all {
		if one {
			n++
		}
	}
	return n
}

func (o Order) check() error {
	if count(o.State != nil, o.Open != nil, o.Close) != 1 {
		return errors.New("an order has to be one thing")
	}
	return nil
}

func (e Event) check() error {
	if count(e.Hello != nil, e.Act != nil, e.Open != nil) != 1 {
		return errors.New("an event has to be one thing")
	}
	if e.Act != nil {
		return e.Act.check()
	}
	return nil
}

func (s Said) check() error {
	if count(s.Ready, s.Size != nil, s.Close, s.Act != nil) != 1 {
		return errors.New("the page has to say one thing")
	}
	if s.Size != nil && (s.Size.W < 1 || s.Size.H < 1 || s.Size.W > 10_000 || s.Size.H > 100_000) {
		return fmt.Errorf("the page can't be %d by %d", s.Size.W, s.Size.H)
	}
	if s.Act != nil {
		return s.Act.check()
	}
	return nil
}

type message interface{ check() error }

// parse reads one message. Nothing unknown can be in it, and nothing behind it.
func parse[M message](text []byte) (M, error) {
	var m, none M
	if len(text) > longest {
		return none, errors.New("a message is too long")
	}
	d := json.NewDecoder(bytes.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return none, err
	}
	if _, err := d.Token(); err != io.EOF {
		return none, errors.New("there is something behind a message")
	}
	if err := m.check(); err != nil {
		return none, err
	}
	return m, nil
}

// Hear reads what the page said.
func Hear(text string) (Said, error) { return parse[Said]([]byte(text)) }

// Read gives each line of r to `each`, until r ends or a line isn't a message. It gives nil at the end of r.
func Read[M message](r io.Reader, each func(M)) error {
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 0, 64<<10), longest)
	for lines.Scan() {
		m, err := parse[M](lines.Bytes())
		if err != nil {
			return err
		}
		each(m)
	}
	return lines.Err()
}

// Write writes one message as a line. A line break within a text is written as \n, so there are none besides the one at the end.
func Write[M message](w io.Writer, m M) error {
	if err := m.check(); err != nil {
		return err
	}
	text, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(text) >= longest {
		return errors.New("a message is too long")
	}
	_, err = w.Write(append(text, '\n'))
	return err
}
