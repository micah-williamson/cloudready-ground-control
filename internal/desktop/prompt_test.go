package desktop

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

func (f *frame) prompt() window.Prompt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state.Settings.Prompt
}

// What was typed is there until it is saved or given up, whatever else happens.
func TestWhatIsTypedStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		has := func(text string) {
			t.Helper()
			if d := f.prompt().Draft; text == "" && d != nil || text != "" && (d == nil || *d != text) {
				t.Errorf("the draft is %v, and not %q", d, text)
			}
		}
		p.show(view.State{Settings: view.Settings{Prompt: "Saved"}})
		p.comes(window.Open{Settings: true})
		synctest.Wait()
		p.act(window.Apart, window.Action{Do: window.KeepPrompt, Value: "Typed"})
		has("Typed")
		p.show(view.State{Settings: view.Settings{Prompt: "Saved", Limit: 7}})
		f.turns(window.Apart, false)
		p.comes(window.Open{Settings: true})
		synctest.Wait()
		has("Typed")
		p.act(window.Apart, window.Action{Do: window.KeepPrompt, Value: "Saved"}) // it is as before again
		has("")
	})
}

// nobody is a Control that isn't logged in and runs nothing.
func nobody(t *testing.T) *control.Control {
	c, _ := nobodyWith(t, func(*settings.Settings) {})
	return c
}

func nobodyWith(t *testing.T, has func(*settings.Settings)) (*control.Control, settings.Store) {
	store := settings.Store{Folder: filepath.Join(t.TempDir(), "settings")}
	if _, err := store.Change(func(s *settings.Settings) error { s.Server = "https://example.com"; has(s); return nil }); err != nil {
		t.Fatal(err)
	}
	c, err := control.New(control.Config{Version: "0.4.0", Computer: "desk", System: protocol.Linux, Store: store, Journal: journal.Open(store.Log()), Runner: &fake.Runner{}, Desktop: fake.NewPerson(), Times: fake.Quick})
	if err != nil {
		t.Fatal(err)
	}
	return c, store
}

// What is saved goes through Control, and the window says what came of it.
func TestSavingInTheWindow(t *testing.T) {
	c, store := nobodyWith(t, func(s *settings.Settings) { s.Prompt = "Earlier" })
	p, f := withFrame()
	p.hands = view.Hands{Control: c, Where: "in the window"}
	p.prompt.look = func() view.State { return view.Of(c.Look()) }
	p.show(p.prompt.look())
	long := strings.Repeat("x", protocol.MaxPrompt+1)
	p.act(window.Apart, window.Action{Do: window.SavePrompt, Value: long})
	if got := f.prompt(); got.Text != "Earlier" || got.Draft == nil || *got.Draft != long || got.Wrong != "it has 4,001 characters, and 4,000 is the most" || got.Saves != 1 {
		t.Errorf("%.300v", got)
	}
	p.act(window.Apart, window.Action{Do: window.KeepPrompt, Value: long}) // it is still that one
	if got := f.prompt(); got.Wrong == "" {
		t.Error("it no longer says why")
	}
	p.act(window.Apart, window.Action{Do: window.KeepPrompt, Value: "Now"})
	if got := f.prompt(); got.Draft == nil || *got.Draft != "Now" || got.Wrong != "" {
		t.Errorf("another text isn't wrong: %.300v", got)
	}
	p.act(window.Apart, window.Action{Do: window.SavePrompt, Value: "Now\n"})
	if got := f.prompt(); got.Text != "Now" || got.Draft != nil || got.Wrong != "" || got.Saves != 2 {
		t.Errorf("%+v", got)
	}
	p.act(window.Apart, window.Action{Do: window.SavePrompt})
	if s, err := store.Load(); err != nil || s.Prompt != "" || f.prompt().Text != "" {
		t.Error("it can't be taken away again:", s.Prompt, err)
	}
	if log, _ := os.ReadFile(store.Log()); !strings.Contains(string(log), "the starting prompt, in the window") || strings.Contains(string(log), "Now") || strings.Contains(string(log), "xxx") {
		t.Errorf("%.2000s", log)
	}
}

func TestToldInTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		var asked []string
		text, slow := "Rules", time.Duration(0)
		p.prompt.told = func(_ context.Context, product string) (string, error) {
			asked = append(asked, product)
			now := text + " of " + product
			time.Sleep(slow)
			if text == "" {
				return "", errors.New("no folder is chosen yet")
			}
			return now, nil
		}
		limit := 0
		changes := func() {
			limit++
			p.show(view.State{Settings: view.Settings{Rules: settings.Settings{AgentLimit: limit}}})
		}
		changes()
		p.comes(window.Open{Settings: true})
		if synctest.Wait(); len(asked) != 0 || f.prompt().Told != nil {
			t.Error("it is read although nobody looks at it")
		}
		is := func(want window.Told) {
			t.Helper()
			synctest.Wait()
			if got := f.prompt().Told; got == nil || *got != want {
				t.Errorf("%+v, and not %+v", got, want)
			}
		}
		p.act(window.Apart, window.Action{Do: window.ReadPrompt, ID: "prod_shop"})
		is(window.Told{ID: "prod_shop", Text: "Rules of prod_shop"})
		p.act(window.Apart, window.Action{Do: window.ReadPrompt, ID: "all"}) // that of the folder of all has no product
		is(window.Told{ID: "all", Text: "Rules of "})

		p.show(view.State{Name: "desk", Settings: p.state.Settings}) // no setting is different, such as when an agent has something to do
		if synctest.Wait(); len(asked) != 2 {
			t.Error("it is read again for nothing")
		}

		// A change while it is read: the later one counts
		slow = time.Second
		changes()
		synctest.Wait()
		text = "New rules"
		changes()
		changes()
		time.Sleep(3 * time.Second)
		is(window.Told{ID: "all", Text: "New rules of "})
		if len(asked) != 4 {
			t.Errorf("read %d times", len(asked))
		}
		slow, text = 0, ""
		changes()
		is(window.Told{ID: "all", Why: "No folder is chosen yet."})
		text = strings.Repeat("a", longestTold)
		changes()
		if synctest.Wait(); f.prompt().Told.Text != "" || !strings.Contains(f.prompt().Told.Why, "outpost prompt") {
			t.Errorf("%.100v", f.prompt().Told)
		}
		f.turns(window.Apart, false)
		read := len(asked)
		changes()
		if synctest.Wait(); f.prompt().Told != nil || len(asked) != read {
			t.Error("it is read on after the window closed")
		}
	})
}

// The longest that the page gives away and that goes into it fits through the pipe, whatever is in it.
func TestPromptFits(t *testing.T) {
	draft := strings.Repeat("\x01", 20_000)
	s := window.State{Settings: window.Settings{Prompt: window.Prompt{Text: strings.Repeat("<", 4000), Draft: &draft, Told: &window.Told{Text: strings.Repeat("<", longestTold)}}}}
	if err := window.Write(io.Discard, window.Order{State: &s}); err != nil {
		t.Error(err)
	}
	if err := window.Write(io.Discard, window.Event{Act: &window.Action{Do: window.SavePrompt, Value: draft}}); err != nil {
		t.Error(err)
	}
}
