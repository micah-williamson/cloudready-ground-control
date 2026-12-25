package desktop

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/view"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// linger is how long a question stays after its answer when nothing follows, so that the next one of the same matter takes its place.
const linger = 700 * time.Millisecond

// holder is what a panel needs of a window.Window.
type holder interface {
	Show(window.State)
	Open(window.Open) error
	Close(window.Which)
}

// panel is the two windows of Outpost as the rest of the program uses them: what is in them, what their presses do, and the questions that come up in them.
type panel struct {
	window holder
	hands  view.Hands
	// lost closes when the window can't open any more. Its questions go to the system then.
	lost chan struct{}
	// tells is there where the window must not open by itself for a question. It tells the person of it, and says whether they pressed that.
	tells func(ctx context.Context, q ask.Question) (token string, pressed bool, err error)

	// fails tells the person why the settings didn't open. The small window has gone with that.
	fails func(error)

	mu       sync.Mutex
	state    view.State
	small    side
	settings side
	count    int
	alone    bool // the small one only came up for a question, so it goes with that
	home     bool // the person opened that to look around, so there is time for what isn't urgent
	// from is where something was pressed last that can ask more, such as another folder.
	from window.Which

	prompt prompt
}

// side is what one of the windows asks.
type side struct {
	open  bool
	asked []*asked // the first one is in the window
	last  *window.Question
}

// in gives that of a window. The caller holds the lock.
func (p *panel) in(which window.Which) *side {
	if which == window.Apart {
		return &p.settings
	}
	return &p.small
}

// question is what is asked there now, or was just now.
func (s *side) question() *window.Question {
	if len(s.asked) > 0 {
		return &s.asked[0].question
	}
	return s.last
}

type asked struct {
	question window.Question
	items    *ask.Items
	answer   chan ask.Answer
}

// show has the window show this state from now on.
func (p *panel) show(s view.State) {
	p.mu.Lock()
	defer p.mu.Unlock()
	other := !reflect.DeepEqual(p.state.Settings.Rules, s.Settings.Rules)
	p.state = s
	if other { // and not each time that an agent does something, because it looks through the whole folder
		p.read()
	}
	p.draw()
}

// draw says what is in the windows. The caller holds the lock.
func (p *panel) draw() {
	s := p.state.Window()
	if s.Question = p.small.question(); s.Question == nil && p.home {
		s.Question = p.state.Settings.Split()
	}
	s.Settings.Question = p.settings.question()
	p.prompt.in(&s.Settings.Prompt)
	p.window.Show(s)
}

// comes opens one of the windows because of a press: the person wants to see it, and not only a question.
func (p *panel) comes(o window.Open) error { return p.opens(o, false) }

// opens does it. With alone, it is only for the question that is there.
func (p *panel) opens(o window.Open, alone bool) error {
	o.Front = true
	p.mu.Lock()
	if o.In() == window.Small {
		if p.alone {
			o.Toggle = false // it goes to the icon, with its question
		}
		p.alone, p.home = alone, !alone && o.Ask == ""
	}
	p.draw()
	p.mu.Unlock()
	err := p.window.Open(o)
	select {
	case <-p.lost:
	default:
		if err != nil { // its program can have ended just now, and then it starts anew
			err = p.window.Open(o)
		}
	}
	if err == nil && o.In() == window.Apart {
		p.mu.Lock()
		waits := len(p.small.asked) > 0 // closing it would be an answer
		p.mu.Unlock()
		if !waits {
			p.window.Close(window.Small)
		}
	}
	return err
}

// pressed is for a press on the icon, which has to come back at once.
func (p *panel) pressed(x, y int) {
	go p.comes(window.Open{At: &window.Point{X: x, Y: y}, Toggle: true, Token: token()})
}

// ask puts a question into the small window, and opens that. What follows from a press in the settings is asked there. It says whether that worked. Closing the
// window is no answer.
func (p *panel) ask(ctx context.Context, q ask.Question) (answer ask.Answer, shown bool) {
	p.mu.Lock()
	p.count++
	one := &asked{asks(fmt.Sprint("question ", p.count), q), q.Items, make(chan ask.Answer, 1)}
	to := &p.small
	if p.from == window.Apart && p.settings.open && ask.WasPressed(ctx) {
		to = &p.settings
	}
	to.asked = append(to.asked, one)
	closed := !to.open
	if closed && p.tells == nil {
		p.alone = true
	}
	p.draw()
	p.mu.Unlock()
	told := make(chan error, 1) // it was told, and the window didn't open for that
	if closed && p.tells != nil {
		here, over := context.WithCancel(ctx)
		defer over()
		go func() {
			token, pressed, err := p.tells(here, q)
			if pressed {
				err = p.opens(window.Open{Token: token}, true)
			}
			if err != nil || !pressed {
				told <- err
			}
		}()
	} else if closed && p.window.Open(window.Open{}) != nil {
		p.take(to, one)
		return ask.None, false
	}
	select {
	case answer = <-one.answer:
		return answer, true
	case err := <-told: // it was closed, or the desktop has no notifications with buttons
		p.take(to, one)
		return ask.None, err == nil
	case <-ctx.Done():
		p.take(to, one)
		return ask.None, true
	case <-p.lost:
		p.take(to, one)
		return ask.None, false
	}
}

// asks is a question of the system as the window has it.
func asks(id string, q ask.Question) window.Question {
	w := window.Question{ID: id, Title: q.Title, Answers: []window.Choice{{Value: view.No, Label: q.No}}}
	if q.Folder != nil {
		w.Texts = []string{q.Folder.Text}
		w.Pick = &window.Pick{Path: q.Folder.Path, About: strings.TrimSuffix(q.Folder.Says, "."), Wrong: q.Folder.Wrong}
		w.Answers[0].Link = true
	} else {
		w.Texts = strings.Split(q.Text, "\n\n")
		if q.Other != "" {
			w.Answers = append(w.Answers, window.Choice{Value: theOther, Label: q.Other})
		}
	}
	yes := window.Choice{Value: view.Yes, Label: q.Yes, Main: true}
	if q.Items != nil {
		w.Texts = []string{q.Items.Text}
		w.Note, yes.Label, yes.Counts = q.Items.Note, q.Items.Yes, true
		for i, one := range q.Items.List {
			w.Items = append(w.Items, window.Item{ID: strconv.Itoa(i), Name: one.Name, About: one.About, Chosen: one.Chosen})
		}
	}
	w.Answers = append(w.Answers, yes)
	return w
}

const theOther = "other"

// take takes a question away, however it ended. What it was about can go on with another one, so the window waits a moment for that.
func (p *panel) take(from *side, one *asked) {
	p.mu.Lock()
	defer p.mu.Unlock()
	first := len(from.asked) > 0 && from.asked[0] == one
	for i := range from.asked {
		if from.asked[i] == one {
			from.asked = append(from.asked[:i:i], from.asked[i+1:]...)
			break
		}
	}
	if !first {
		return
	}
	last := one.question
	from.last = &last
	if len(from.asked) > 0 {
		p.draw()
	}
	time.AfterFunc(linger, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if from.last != &last {
			return
		}
		from.last = nil
		if len(from.asked) > 0 {
			return
		}
		if from == &p.small && p.alone && from.open {
			p.window.Close(window.Small)
			return
		}
		p.draw()
	})
}

// act does what was pressed in one of the windows.
func (p *panel) act(in window.Which, a window.Action) {
	p.mu.Lock()
	here := p.in(in)
	var one *asked
	if len(here.asked) > 0 && here.asked[0].question.ID == a.ID && (a.Do == window.Answer || a.Do == window.ChooseFolder) {
		one = here.asked[0]
	}
	state, over := p.state, here.last != nil && here.last.ID == a.ID
	if one == nil && !over && slices.Contains([]window.Do{window.ChooseFolder, window.UndoMove, window.FinishMove, window.LogOut}, a.Do) {
		p.from = in
	}
	p.mu.Unlock()
	switch {
	case one != nil:
		if one.items != nil && a.Value == view.Yes { // before the answer, so nobody reads them meanwhile
			for i := range one.items.List {
				one.items.List[i].Chosen = slices.Contains(a.Items, strconv.Itoa(i))
			}
		}
		one.answer <- map[string]ask.Answer{view.Yes: ask.Yes, view.No: ask.No, theOther: ask.Other, "": ask.Other}[a.Value]
		p.take(here, one)
		return
	case over: // pressed twice
		return
	case a.Do == window.OpenSettings:
		go func() { // it is only open after the window heard of this press
			err := p.comes(window.Open{Settings: true})
			select {
			case <-p.lost:
				if err != nil && p.fails != nil {
					p.fails(err)
				}
			default:
			}
		}()
		return
	case p.prompts(state, a):
		return
	}
	p.hands.Do(state.Pressed(a)) // a failure is in the log
	p.mu.Lock()
	defer p.mu.Unlock()
	p.draw() // the window goes on with what counts, also when nothing came of it
}

// shown hears that one of the windows opened or closed.
func (p *panel) shown(in window.Which, open bool) {
	p.mu.Lock()
	one := p.in(in)
	one.open = open
	if open {
		p.mu.Unlock()
		return
	}
	closed := one.asked
	one.asked, one.last = nil, nil
	if in == window.Small {
		p.alone, p.home = false, false
	} else {
		p.from = window.Small
		p.prompt.closed()
	}
	p.draw()
	p.mu.Unlock()
	for _, one := range closed {
		one.answer <- ask.None
	}
}
