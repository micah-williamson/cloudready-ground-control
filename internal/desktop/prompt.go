package desktop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/view"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// prompt is the starting prompt in the settings: what the person types there, and what Outpost tells agents. What is typed is only in here until it is saved: in
// no file, and in no log. All of it is under the lock of the panel.
type prompt struct {
	told func(ctx context.Context, product string) (string, error)
	look func() view.State // that of now, right after a change

	draft *string
	wrong string
	saves int

	// While the page shows what Outpost tells an agent, that is read again after each change of the settings.
	reads   bool
	product string // the id, or empty for all
	named   string // what the page calls it
	busy    bool
	again   bool // something changed while it was read
	shows   *window.Told
}

// longestTold is how much of Outpost's part goes into the window. It is some thousand characters, and more with hundreds of websites in the list.
const longestTold = 100_000

// in adds all that to what the window shows.
func (q *prompt) in(w *window.Prompt) {
	w.Draft, w.Wrong, w.Saves, w.Told = q.draft, q.wrong, q.saves, q.shows
}

// closed is for when the settings closed. What was typed stays.
func (q *prompt) closed() { q.reads, q.shows = false, nil }

// prompts does what was pressed there, and says whether it was something of that.
func (p *panel) prompts(state view.State, a window.Action) bool {
	q := &p.prompt
	switch a.Do {
	case window.KeepPrompt:
		p.mu.Lock()
		defer p.mu.Unlock()
		if q.draft != nil && a.Value != *q.draft {
			q.wrong = "" // that was about the text before
		}
		if q.draft = &a.Value; a.Value == p.state.Settings.Prompt {
			q.draft, q.wrong = nil, ""
		}
		p.draw()
	case window.SavePrompt:
		err := p.hands.Do(state.Pressed(a))
		now := q.look() // the window hears of the change itself only later, and would show the earlier text until then
		p.mu.Lock()
		defer p.mu.Unlock()
		q.saves++
		if q.draft, q.wrong = nil, ""; err != nil {
			q.draft, q.wrong = &a.Value, err.Error()
		}
		p.state = now
		p.read()
		p.draw()
	case window.ReadPrompt:
		p.mu.Lock()
		defer p.mu.Unlock()
		q.reads, q.product, q.named = true, state.Pressed(a).ID, a.ID
		p.read()
	default:
		return false
	}
	return true
}

// read has what Outpost tells an agent in the window as soon as it is there. The caller holds the lock.
func (p *panel) read() {
	q := &p.prompt
	if !q.reads {
		return
	}
	if q.busy {
		q.again = true
		return
	}
	q.busy = true
	product, named := q.product, q.named
	go func() {
		ctx, over := context.WithTimeout(context.Background(), 20*time.Second)
		defer over()
		text, err := q.told(ctx, product)
		next := window.Told{ID: named, Text: text}
		if len(text) > longestTold {
			err = fmt.Errorf("it is too long for this window. “outpost prompt” in a terminal has all of it")
		}
		if err != nil {
			why := err.Error()
			next.Text, next.Why = "", strings.ToUpper(why[:1])+why[1:]+"."
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		q.busy = false
		if q.again {
			q.again = false
			p.read()
		}
		if q.reads && q.named == named && (q.shows == nil || *q.shows != next) {
			q.shows = &next
			p.draw()
		}
	}()
}
