package desktop

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/view"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// frame is a window that opens and closes as it is told.
type frame struct {
	p     *panel
	mu    sync.Mutex
	state window.State
	opens []window.Open
	open  bool // the small one
	apart bool // that of the settings
	fails bool
}

func (f *frame) Show(s window.State)   { f.mu.Lock(); defer f.mu.Unlock(); f.state = s }
func (f *frame) Close(in window.Which) { go f.turns(in, false) }
func (f *frame) Open(o window.Open) error {
	f.mu.Lock()
	f.opens = append(f.opens, o)
	fails, open := f.fails, !(o.Toggle && f.open && o.In() == window.Small)
	f.mu.Unlock()
	if fails {
		return errors.New("it can't")
	}
	f.turns(o.In(), open)
	return nil
}

func (f *frame) is(open bool) { f.turns(window.Small, open) }

func (f *frame) turns(in window.Which, open bool) {
	f.mu.Lock()
	is := &f.open
	if in == window.Apart {
		is = &f.apart
	}
	new := *is != open
	*is = open
	f.mu.Unlock()
	if new {
		f.p.shown(in, open)
	}
}

func (f *frame) question() *window.Question {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state.Question
}

func withFrame() (*panel, *frame) {
	p := &panel{lost: make(chan struct{})}
	f := &frame{p: p}
	p.window = f
	p.show(view.State{Name: "sam-desktop"})
	return p, f
}

type said struct {
	answer ask.Answer
	shown  bool
}

// later is when a window that only came for a question has gone again.
func later() {
	time.Sleep(time.Second)
	synctest.Wait()
}

func (p *panel) asks(ctx context.Context, q ask.Question) chan said {
	all := make(chan said, 1)
	go func() { answer, shown := p.ask(ctx, q); all <- said{answer, shown} }()
	synctest.Wait()
	return all
}

var connects = ask.Question{Title: "Connect this computer to Shop?", Text: "Agents of the product Shop can then run here.\n\n4 people can use it.", Yes: "Connect", Other: "Only for me", No: "Don’t connect"}

func TestQuestionsInTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		for value, want := range map[string]ask.Answer{view.Yes: ask.Yes, view.No: ask.No, theOther: ask.Other} {
			all := p.asks(t.Context(), connects)
			q := f.question()
			if !f.open || q == nil || q.Title != connects.Title || len(q.Texts) != 2 || len(q.Answers) != 3 || f.opens[len(f.opens)-1].At != nil {
				t.Fatalf("%+v", q)
			}
			p.act(window.Small, window.Action{Do: window.Answer, ID: q.ID, Value: value})
			if got := <-all; got != (said{want, true}) {
				t.Errorf("%s is %+v", value, got)
			}
			// The next question of the same matter takes its place, without a moment in between
			folder := p.asks(t.Context(), ask.Question{Title: "Where are the projects of Shop?", Yes: "Use this folder", Other: "Choose another folder", No: "Later",
				Folder: &ask.Folder{Text: "Its agents see only this folder.", Path: "~/products/shop", Says: "New and empty."}})
			before := len(f.opens)
			p.act(window.Small, window.Action{Do: window.Answer, ID: q.ID, Value: view.Yes}) // pressed twice: this isn't an answer to the next one
			if q = f.question(); q.Pick == nil || q.Pick.About != "New and empty" || len(q.Answers) != 2 {
				t.Fatalf("%+v", q)
			}
			p.act(window.Small, window.Action{Do: window.ChooseFolder, ID: q.ID})
			if got := <-folder; got != (said{ask.Other, true}) {
				t.Errorf("another folder is %+v", got)
			}
			if later(); f.open || len(f.opens) != before {
				t.Error("the window stays, although it only came for the question")
			}
		}
	})
}

func TestAQuestionThatEndsWithoutAnAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		all := p.asks(t.Context(), connects)
		f.is(false) // Escape, or its program ended
		if got := <-all; got != (said{ask.None, true}) {
			t.Errorf("closed: %+v", got)
		}
		ctx, answered := context.WithCancel(t.Context()) // in another place
		all = p.asks(ctx, connects)
		answered()
		if got := <-all; got != (said{ask.None, true}) {
			t.Errorf("answered elsewhere: %+v", got)
		}
		if later(); f.open || f.question() != nil {
			t.Error("it is still there")
		}
		all = p.asks(t.Context(), connects)
		close(p.lost)
		if got := <-all; got.shown {
			t.Error("nobody else asks when the window can't open any more")
		}
		f.fails = true
		f.is(false)
		if got := <-p.asks(t.Context(), connects); got.shown {
			t.Error("nobody else asks when the window doesn't open")
		}
	})
}

// A press on the icon while a question is there brings that to the icon, and the window stays after the answer.
func TestTheIconIsPressedDuringAQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		all := p.asks(t.Context(), connects)
		p.pressed(1200, 780)
		synctest.Wait()
		if o := f.opens[len(f.opens)-1]; o.Toggle || o.At == nil || len(all) > 0 {
			t.Errorf("%+v", o)
		}
		p.act(window.Small, window.Action{Do: window.Answer, ID: f.question().ID, Value: view.Yes})
		if later(); !f.open || f.question() != nil || (<-all).answer != ask.Yes {
			t.Error("the window closed, or still has the question")
		}
		p.pressed(1200, 780)
		if synctest.Wait(); f.open {
			t.Error("a second press doesn't close it")
		}
	})
}

// Only what the person chose counts for the yes.
func TestAListToChooseFrom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		list := &ask.Items{Text: "From ~/dev to ~/products/shop.", Yes: "Move", Note: "You can undo it.", List: []ask.Item{{Name: "shop", Chosen: true}, {Name: "shop-api", Chosen: true}, {Name: "notes"}}}
		all := p.asks(t.Context(), ask.Question{Title: "Move the projects of Shop?", Text: "From ~/dev to ~/products/shop: shop, shop-api.", Yes: "Move 2 projects", No: "Start empty", Items: list})
		q := f.question()
		if len(q.Items) != 3 || q.Texts[0] != list.Text || !q.Items[1].Chosen || q.Items[2].Chosen || q.Answers[1].Label != "Move" || !q.Answers[1].Counts {
			t.Fatalf("%+v", q)
		}
		p.act(window.Small, window.Action{Do: window.Answer, ID: q.ID, Value: view.Yes, Items: []string{q.Items[0].ID, q.Items[2].ID}})
		if got := <-all; got.answer != ask.Yes || !list.List[0].Chosen || list.List[1].Chosen || !list.List[2].Chosen {
			t.Errorf("%+v, %+v", got, list.List)
		}
	})
}

// Products that share a folder are only asked about when the person opened the window.
func TestSplitOnlyComesWithAPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		p.show(view.State{Settings: view.Settings{Folders: []view.Folder{{ID: "prod_shop", Name: "Shop", Path: "~/dev", With: 1}, {ID: "prod_blog", Name: "Blog", Path: "~/dev", With: 1}}}})
		all := p.asks(t.Context(), connects)
		p.act(window.Small, window.Action{Do: window.Answer, ID: f.question().ID, Value: view.No})
		<-all
		if later(); f.open {
			t.Error("the window stays")
		}
		p.pressed(1200, 780)
		if synctest.Wait(); f.question() == nil || len(f.question().Folders) != 2 {
			t.Errorf("%+v", f.question())
		}
	})
}

// On Wayland a window that opens by itself takes the keyboard, so a question is told first.
func TestAQuestionIsToldWhereTheWindowWouldTakeTheKeyboard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		type press struct {
			token   string
			pressed bool
			err     error
		}
		presses, told := make(chan press), 0
		p.tells = func(ctx context.Context, q ask.Question) (string, bool, error) {
			told++
			select {
			case one := <-presses:
				return one.token, one.pressed, one.err
			case <-ctx.Done():
				return "", false, nil
			}
		}
		// A press opens the window with the question, and is no answer itself
		all := p.asks(t.Context(), connects)
		if f.open || told != 1 {
			t.Fatal("the window opened by itself, or nobody was told", told)
		}
		presses <- press{token: "token-1", pressed: true}
		synctest.Wait()
		if q := f.question(); !f.open || q == nil || q.Title != connects.Title || f.opens[0].Token != "token-1" || !f.opens[0].Front || len(all) > 0 {
			t.Fatalf("%+v, %+v", q, f.opens)
		}
		p.act(window.Small, window.Action{Do: window.Answer, ID: f.question().ID, Value: view.Yes})
		if got := <-all; got != (said{ask.Yes, true}) {
			t.Errorf("%+v", got)
		}
		if later(); f.open {
			t.Error("the window stays, although it only came for the question")
		}

		// Closed without a press, nothing is answered. Without notifications, the system asks
		for one, want := range map[press]said{{}: {ask.None, true}, {err: errors.New("no buttons")}: {ask.None, false}} {
			all = p.asks(t.Context(), connects)
			presses <- one
			if got := <-all; got != want || f.open {
				t.Errorf("%+v is %+v, open: %v", one, got, f.open)
			}
			later()
		}

		// Opened in another way meanwhile, the question is there too, and answering it takes the notification away
		all = p.asks(t.Context(), connects)
		p.comes(window.Open{Token: "token-2"})
		synctest.Wait()
		p.act(window.Small, window.Action{Do: window.Answer, ID: f.question().ID, Value: view.No})
		if got := <-all; got != (said{ask.No, true}) {
			t.Errorf("%+v", got)
		}
		synctest.Wait() // fails when the notification is still waiting at the end
		before := told
		all = p.asks(t.Context(), connects) // the window is open already
		if told != before || f.question() == nil {
			t.Error("told although the window is open")
		}
		p.act(window.Small, window.Action{Do: window.Answer, ID: f.question().ID, Value: view.No})
		<-all
	})
}

// Settings in the small window opens those and closes it, and so does the menu. When a question waits in it, it stays: closing it would be an answer.
func TestSettingsOpenApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		p.pressed(1200, 780)
		synctest.Wait()
		p.act(window.Small, window.Action{Do: window.OpenSettings})
		if synctest.Wait(); f.open || !f.apart || !f.opens[1].Settings || !f.opens[1].Front {
			t.Errorf("%v %v %+v", f.open, f.apart, f.opens)
		}
		p.pressed(1200, 780)
		if synctest.Wait(); !f.open || !f.apart {
			t.Error("the icon doesn't open the small one beside the settings")
		}
		all := p.asks(t.Context(), connects)
		p.comes(window.Open{Settings: true, Token: "token-1"})
		if synctest.Wait(); !f.open || f.question() == nil || f.settings().Question != nil || len(all) > 0 {
			t.Error("the question went")
		}
		f.turns(window.Apart, false)
		p.act(window.Small, window.Action{Do: window.Answer, ID: f.question().ID, Value: view.Yes})
		if got := <-all; got != (said{ask.Yes, true}) {
			t.Errorf("%+v", got)
		}
	})
}

func (f *frame) settings() window.Settings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state.Settings
}

// What follows from a press in the settings is asked there, and all else in the small window.
func TestQuestionsInTheSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		p.hands.Control = nobody(t)
		moves := ask.Question{Title: "Move them?", Yes: "Move", No: "Start empty"}
		p.comes(window.Open{Settings: true})
		p.act(window.Apart, window.Action{Do: window.UndoMove, ID: "moved_1"})
		pressed := p.asks(ask.Pressed(t.Context()), moves)
		other := p.asks(t.Context(), connects) // comes from CloudReady at the same time
		there, here := f.settings().Question, f.question()
		if there == nil || there.Title != moves.Title || here == nil || here.Title != connects.Title || !f.open {
			t.Fatalf("%+v, %+v", there, here)
		}
		p.act(window.Small, window.Action{Do: window.Answer, ID: there.ID, Value: view.Yes}) // not that of this window
		if len(pressed) > 0 {
			t.Error("the other window answered it")
		}
		p.act(window.Apart, window.Action{Do: window.Answer, ID: there.ID, Value: view.Yes})
		if got := <-pressed; got != (said{ask.Yes, true}) || len(other) > 0 {
			t.Errorf("%+v", got)
		}
		if later(); f.settings().Question != nil || !f.apart || f.question() == nil {
			t.Error("it is still there, or the settings closed")
		}

		// Closing the settings is no answer, and leaves the other question alone
		pressed = p.asks(ask.Pressed(t.Context()), moves)
		f.turns(window.Apart, false)
		if got := <-pressed; got != (said{ask.None, true}) || len(other) > 0 {
			t.Errorf("%+v", got)
		}
		pressed = p.asks(ask.Pressed(t.Context()), moves) // nobody would see it there now
		p.act(window.Small, window.Action{Do: window.Answer, ID: here.ID, Value: view.No})
		<-other
		if q := f.question(); q == nil || q.Title != moves.Title {
			t.Fatalf("%+v", q)
		}
		p.act(window.Small, window.Action{Do: window.Answer, ID: f.question().ID, Value: view.No})
		<-pressed

		// Pressed in the small window, it is asked there
		later()
		p.comes(window.Open{Settings: true})
		synctest.Wait()
		p.act(window.Small, window.Action{Do: window.ChooseFolder, ID: "prod_shop"})
		pressed = p.asks(ask.Pressed(t.Context()), moves)
		if f.settings().Question != nil || f.question() == nil {
			t.Error("it is asked in the settings")
		}
		f.is(false)
		<-pressed
	})
}

// Both windows are gone then, so the person hears why in another way.
func TestSettingsCanNotOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, f := withFrame()
		var told []error
		p.fails = func(err error) { told = append(told, err) }
		press := func() {
			p.act(window.Small, window.Action{Do: window.OpenSettings})
			synctest.Wait()
		}
		if press(); len(told) != 0 || !f.apart {
			t.Error(told)
		}
		f.fails = true
		if press(); len(told) != 0 { // the small one is still there, to try it again
			t.Error(told)
		}
		close(p.lost)
		if press(); len(told) != 1 {
			t.Error(told)
		}
	})
}
