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
	Close()
}

// panel is the window of Outpost as the rest of the program uses it: what is in it, what its presses do, and the questions that come up in it.
type panel struct {
	window holder
	hands  view.Hands
	// lost closes when the window can't open any more. Its questions go to the system then.
	lost chan struct{}
	// tells is there where the window must not open by itself for a question. It tells the person of it, and says whether they pressed that.
	tells func(ctx context.Context, q ask.Question) (token string, pressed bool, err error)

	mu    sync.Mutex
	state view.State
	asked []*asked // the first one is in the window
	last  *window.Question
	count int
	open  bool
	alone bool // it only came up for a question, so it goes with that
	home  bool // the person opened it to look around, so there is time for what isn't urgent

	prompt prompt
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

// draw says what is in the window. The caller holds the lock.
func (p *panel) draw() {
	s := p.state.Window()
	switch {
	case len(p.asked) > 0:
		s.Question = &p.asked[0].question
	case p.last != nil:
		s.Question = p.last
	case p.home:
		s.Question = p.state.Settings.Split()
	}
	p.prompt.in(&s.Settings.Prompt)
	p.window.Show(s)
}

// comes opens the window because of a press: the person wants to see it, and not only a question.
func (p *panel) comes(o window.Open) error { return p.opens(o, false) }

// opens does it. With alone, it is only for the question that is there.
func (p *panel) opens(o window.Open, alone bool) error {
	p.mu.Lock()
	if p.alone {
		o.Toggle = false // it goes to the icon, with its question
	}
	p.alone, p.home, o.Front = alone, !alone && !o.Settings && !o.Limit && o.Ask == "", true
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
	return err
}

// pressed is for a press on the icon, which has to come back at once.
func (p *panel) pressed(x, y int) {
	go p.comes(window.Open{At: &window.Point{X: x, Y: y}, Toggle: true, Token: token()})
}

// ask puts a question into the window, and opens that. It says whether that worked. Closing the window is no answer.
func (p *panel) ask(ctx context.Context, q ask.Question) (answer ask.Answer, shown bool) {
	p.mu.Lock()
	p.count++
	one := &asked{asks(fmt.Sprint("question ", p.count), q), q.Items, make(chan ask.Answer, 1)}
	p.asked = append(p.asked, one)
	closed := !p.open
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
		p.take(one)
		return ask.None, false
	}
	select {
	case answer = <-one.answer:
		return answer, true
	case err := <-told: // it was closed, or the desktop has no notifications with buttons
		p.take(one)
		return ask.None, err == nil
	case <-ctx.Done():
		p.take(one)
		return ask.None, true
	case <-p.lost:
		p.take(one)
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
func (p *panel) take(one *asked) {
	p.mu.Lock()
	defer p.mu.Unlock()
	first := len(p.asked) > 0 && p.asked[0] == one
	for i := range p.asked {
		if p.asked[i] == one {
			p.asked = append(p.asked[:i:i], p.asked[i+1:]...)
			break
		}
	}
	if !first {
		return
	}
	last := one.question
	p.last = &last
	if len(p.asked) > 0 {
		p.draw()
	}
	time.AfterFunc(linger, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.last != &last {
			return
		}
		p.last = nil
		if len(p.asked) > 0 {
			return
		}
		if p.alone && p.open {
			p.window.Close()
			return
		}
		p.draw()
	})
}

// act does what was pressed in the window.
func (p *panel) act(a window.Action) {
	p.mu.Lock()
	var one *asked
	if len(p.asked) > 0 && p.asked[0].question.ID == a.ID && (a.Do == window.Answer || a.Do == window.ChooseFolder) {
		one = p.asked[0]
	}
	state, over := p.state, p.last != nil && p.last.ID == a.ID
	p.mu.Unlock()
	switch {
	case one != nil:
		if one.items != nil && a.Value == view.Yes { // before the answer, so nobody reads them meanwhile
			for i := range one.items.List {
				one.items.List[i].Chosen = slices.Contains(a.Items, strconv.Itoa(i))
			}
		}
		one.answer <- map[string]ask.Answer{view.Yes: ask.Yes, view.No: ask.No, theOther: ask.Other, "": ask.Other}[a.Value]
		p.take(one)
		return
	case over: // pressed twice
		return
	case p.prompts(state, a):
		return
	}
	p.hands.Do(state.Pressed(a)) // a failure is in the log
	p.mu.Lock()
	defer p.mu.Unlock()
	p.draw() // the window goes on with what counts, also when nothing came of it
}

// shown hears that the window opened or closed.
func (p *panel) shown(open bool) {
	p.mu.Lock()
	p.open = open
	if open {
		p.mu.Unlock()
		return
	}
	p.alone, p.home, p.last = false, false, nil
	p.prompt.closed()
	closed := p.asked
	p.asked = nil
	p.draw()
	p.mu.Unlock()
	for _, one := range closed {
		one.answer <- ask.None
	}
}
