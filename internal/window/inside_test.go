package window

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pretend is a system with a view that shows nothing, and a page that answers as the real one does.
type pretend struct {
	hears
	do     chan func()
	broken error
	silent bool // the page never says that it is ready
	stuck  bool // the page never says its size
	loses  bool // something else has the keyboard as soon as it comes up
	made   int
	did    []string // on the thread
	apart  *pretend // that of the settings
}

func (v *pretend) run(script string) {
	name, _, _ := strings.Cut(script, "(")
	v.did = append(v.did, name)
	if name == "outpost.open" && !v.stuck {
		v.said(`{"size":{"w":400,"h":300}}`)
	}
}
func (v *pretend) place(o Open, size Size, first bool) {
	v.did = append(v.did, fmt.Sprint("place ", size.W, " ", size.H, " ", first))
	if v.loses {
		v.left()
	}
}
func (v *pretend) front() { v.did = append(v.did, "front") }
func (v *pretend) hide() {
	v.did = append(v.did, "hide")
	v.left() // as Windows does: the window that is hidden loses the keyboard
}
func (v *pretend) end() { v.did = append(v.did, "end") }

func pretending(t *testing.T, change func(*pretend, *Config)) (*inside, *pretend, chan string) {
	v := &pretend{do: make(chan func(), 1000)}
	v.apart = &pretend{do: v.do}
	of := func(in Which) *pretend {
		if in == Apart {
			return v.apart
		}
		return v
	}
	told := make(chan string, 100)
	c := Config{Times: Times{Start: 200 * time.Millisecond, Open: 200 * time.Millisecond, Idle: time.Minute},
		Act:   func(in Which, a Action) { told <- strings.TrimSpace(fmt.Sprint("act ", a.Do, " ", a.ID, " ", in)) },
		Shown: func(in Which, open bool) { of(in).did = append(of(in).did, fmt.Sprint("shown ", open)) },
		Lost:  func(err error) { told <- "lost " + err.Error() },
		Log:   func(f string, a ...any) { told <- "log " + fmt.Sprintf(f, a...) },
	}
	if change != nil {
		change(v, &c)
	}
	over := make(chan struct{})
	var all sync.WaitGroup
	all.Go(func() {
		for {
			select {
			case do := <-v.do:
				do()
			case <-over:
				return
			}
		}
	})
	w := newInside(c, system{
		later: func(do func()) { v.do <- do },
		on:    func() bool { return false },
		make: func(_ Config, in Which, html string, h hears) (view, error) {
			v := of(in)
			if (html == "the settings") != (in == Apart) {
				t.Error(in, html)
			}
			v.hears = h
			v.made++
			if v.broken != nil {
				return nil, v.broken
			}
			if !v.silent {
				v.do <- func() { v.said(`{"ready":true}`) }
			}
			return v, nil
		},
	}, func(settings bool) string {
		if settings {
			return "the settings"
		}
		return "the page"
	})
	t.Cleanup(func() { w.End(); close(over); all.Wait() })
	w.Show(State{Name: "sam-desktop", Products: []Product{{Name: "Orchard", Agents: []Agent{{ID: "start_1", Chat: true}}}}})
	return w, v, told
}

// on runs something on the thread of the view, and waits for it.
func (v *pretend) on(do func()) {
	over := make(chan struct{})
	v.do <- func() { do(); close(over) }
	<-over
}

func (v *pretend) saw(t *testing.T, want ...string) {
	t.Helper()
	v.on(func() {
		if !slices.Equal(v.did, want) {
			t.Errorf("%q, not %q", v.did, want)
		}
		v.did = nil
	})
}

func next(t *testing.T, told chan string, want string) {
	t.Helper()
	select {
	case got := <-told:
		if !strings.Contains(got, want) {
			t.Errorf("%q, not %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Errorf("%q never came", want)
	}
}

func TestInside(t *testing.T) {
	w, v, told := pretending(t, nil)
	icon := Open{At: &Point{X: 1, Y: 2}, Toggle: true}
	if err := w.Try(); err != nil {
		t.Fatal(err)
	}
	v.saw(t, "outpost.state")
	if err := w.Open(icon); err != nil {
		t.Fatal(err)
	}
	v.saw(t, "outpost.open", "place 400 300 true", "shown true")
	v.on(func() { v.said(`{"size":{"w":400,"h":500}}`) })
	v.on(func() { v.moved() })
	v.saw(t, "place 400 500 false", "place 400 500 false")
	v.on(func() { v.said(`{"act":{"do":"stop","id":"start_9"}}`); v.said(`{"act":{"do":"stop","id":"start_1"}}`) })
	next(t, told, "log \"stop\" was pressed in the window, and not done")
	next(t, told, "act stop start_1")
	w.Show(State{Name: "new"})
	v.saw(t, "outpost.state")

	w.Open(icon) // it is open, so a press closes it
	v.saw(t, "hide", "shown false")
	w.Open(icon)
	v.on(func() { v.left() }) // the press took the keyboard first
	w.Open(icon)
	v.saw(t, "outpost.open", "place 400 300 true", "shown true", "hide", "shown false")
	time.Sleep(again)
	w.Open(icon)
	v.on(func() { v.said(`{"close":true}`) }) // Escape
	w.Open(icon)
	v.saw(t, "outpost.open", "place 400 300 true", "shown true", "hide", "shown false", "outpost.open", "place 400 300 true", "shown true")

	w.Open(Open{}) // a question by itself has a frame, and stays when something else is pressed
	v.on(func() { v.left() })
	v.saw(t, "hide", "outpost.open", "place 400 300 true")
	w.Open(Open{At: &Point{X: 1, Y: 2}}) // it goes to the icon
	v.saw(t, "hide", "outpost.open", "place 400 300 true")
	v.on(func() { v.close() })
	v.saw(t, "hide", "shown false")
	w.Close(Small)
	w.Open(icon)
	w.Close(Small)
	v.saw(t, "outpost.open", "place 400 300 true", "shown true", "hide", "shown false")
	w.End()
	v.saw(t, "end")
	if w.Open(icon) == nil || v.made != 1 {
		t.Error("it opened after the end")
	}
	if len(told) > 0 {
		t.Error(<-told)
	}
}

// The settings are a window of their own: neither closes, moves or changes the other, and there is only one of each.
func TestSettingsBesideTheSmallOne(t *testing.T) {
	w, v, told := pretending(t, nil)
	icon, settings := Open{At: &Point{X: 1, Y: 2}, Toggle: true}, Open{Settings: true, At: &Point{X: 1, Y: 2}, Toggle: true}
	w.Open(icon)
	if err := w.Open(settings); err != nil {
		t.Fatal(err)
	}
	v.saw(t, "outpost.state", "outpost.open", "place 400 300 true", "shown true")
	v.apart.saw(t, "outpost.state", "outpost.open", "place 400 300 true", "shown true")
	v.on(func() {
		if v.apart.left(); v.apart.did != nil {
			t.Error("it closed for a press elsewhere:", v.apart.did)
		}
		v.apart.said(`{"size":{"w":400,"h":900}}`)
		v.apart.moved()
	})
	w.Open(settings) // comes to the front as it is, and only the limit is a place in it
	w.Open(Open{Limit: true})
	v.apart.saw(t, "front", "outpost.open", "front")
	w.Open(icon)
	v.saw(t, "hide", "shown false")
	w.Open(icon)
	v.saw(t, "outpost.open", "place 400 300 true", "shown true")
	w.Show(State{Name: "new", Settings: Settings{Folders: []Folder{{ID: "product_1"}}}})
	v.saw(t, "outpost.state")
	v.apart.saw(t, "outpost.state")
	v.on(func() { v.apart.said(`{"act":{"do":"choose-folder","id":"product_1"}}`) })
	next(t, told, "act choose-folder product_1 settings")
	v.on(func() { v.apart.quit() })
	next(t, told, "act quit  settings")
	w.Close(Small)
	v.saw(t, "hide", "shown false")
	v.on(func() { v.apart.close() })
	v.apart.saw(t, "hide", "shown false")
	w.Open(settings)
	w.Close(Apart)
	v.apart.saw(t, "outpost.open", "place 400 300 true", "shown true", "hide", "shown false")
	w.End()
	v.saw(t, "end")
	v.apart.saw(t, "end")
	if v.made != 1 || v.apart.made != 1 || len(told) > 0 {
		t.Error(v.made, v.apart.made, len(told))
	}
}

// It can lose the keyboard while it comes up. Then it is closed, and Outpost must not think that it is open: a question would never be seen.
func TestInsideThatLosesTheKeyboard(t *testing.T) {
	w, v, _ := pretending(t, func(v *pretend, _ *Config) { v.loses = true })
	if err := w.Open(Open{At: &Point{X: 1, Y: 2}}); err != nil {
		t.Fatal(err)
	}
	v.saw(t, "outpost.state", "outpost.open", "place 400 300 true", "hide")
}

// Where the window can't come up, the menu takes over at once, and only once.
func TestInsideThatFails(t *testing.T) {
	for why, change := range map[string]func(*pretend, *Config){
		"no web view":   func(v *pretend, _ *Config) { v.broken = errors.New("no web view") },
		"start in time": func(v *pretend, _ *Config) { v.silent = true },
		"open in time":  func(v *pretend, _ *Config) { v.stuck = true },
	} {
		w, _, told := pretending(t, change)
		if err := w.Open(Open{}); err == nil || !strings.Contains(err.Error(), why) {
			t.Error(why, err)
		}
		if w.Open(Open{}) == nil {
			t.Error(why, "it opened")
		}
		next(t, told, "log The window can't open")
		next(t, told, "lost ")
		if len(told) > 0 {
			t.Error(why, <-told)
		}
	}
}

// One crash is only a crash. After the second one, the menu takes over.
func TestInsideThatCrashes(t *testing.T) {
	w, v, told := pretending(t, nil)
	for i := range 2 {
		if err := w.Open(Open{}); err != nil {
			t.Fatal(i, err)
		}
		v.on(func() { v.failed(errors.New("it crashed")) })
		next(t, told, "log The window ended by itself: it crashed")
	}
	next(t, told, "log The window can't open")
	next(t, told, "lost it ended by itself twice")
	if w.Try() == nil || v.made != 2 {
		t.Error("it started again")
	}
}

// What the page can't say ends it.
func TestInsideWithAnotherPage(t *testing.T) {
	w, v, told := pretending(t, nil)
	w.Open(Open{})
	v.on(func() { v.said(`{"act":{"do":"run","value":"ls"}}`) })
	next(t, told, "log The window ended by itself")
	v.saw(t, "outpost.state", "outpost.open", "place 400 300 true", "shown true", "end", "shown false")
}

// It goes away some time after it was closed, and not while it is open.
func TestInsideRests(t *testing.T) {
	w, v, told := pretending(t, func(_ *pretend, c *Config) { c.Times.Idle = 50 * time.Millisecond })
	w.Open(Open{})
	time.Sleep(150 * time.Millisecond)
	v.saw(t, "outpost.state", "outpost.open", "place 400 300 true", "shown true")
	v.on(func() { v.close() })
	time.Sleep(150 * time.Millisecond)
	v.saw(t, "hide", "shown false", "end")
	if err := w.Open(Open{}); err != nil || v.made != 2 {
		t.Error(err, v.made)
	}
	if len(told) > 0 {
		t.Error(<-told)
	}
}
