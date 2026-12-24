// Package desktop has the icon with its window, or with a menu where that can't open, and asks the person in the window or with what the system has.
package desktop

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

const name = "Outpost"

// What the question about the agent limit says.
const (
	limitTitle = "Agent limit"
	limitText  = "How many agents run at a time on this computer, also those of others. Agents that run already aren’t stopped."
)

// Desktop is the one of the person who is logged in to this computer.
type Desktop struct {
	// Program is the full path of Outpost, and Version its version. The window needs both.
	Program, Version string
	// Folder is one that only the window has, in that of Outpost.
	Folder string

	mu    sync.Mutex
	panel *panel        // while the window works
	came  chan struct{} // closes when that begins
}

// inWindow gives the window, or nil and what closes when there is one.
func (d *Desktop) inWindow() (*panel, <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.came == nil {
		d.came = make(chan struct{})
	}
	return d.panel, d.came
}

// works says that the window can open from now on, or with nil that it can't any more.
func (d *Desktop) works(p *panel) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.panel = p
	if p != nil && d.came != nil {
		close(d.came)
	}
	d.came = nil
}

// Screen gives the variables with which a program finds the screen, or nil when there is none.
func Screen() []string { return screen() }

// Missing says why there is no icon. It is empty when there is one.
func (*Desktop) Missing() string { return missing() }

// Ask shows the question in the window. Without that, and for one that the window has in its list, it is a notification on Linux, which leaves the keyboard
// alone, and on the others a small dialog of the system.
func (d *Desktop) Ask(ctx context.Context, q ask.Question) (ask.Answer, error) {
	for {
		p, came := d.inWindow()
		if p != nil && !q.Listed {
			if answer, shown := p.ask(ctx, q); shown {
				return answer, nil
			}
		}
		// Outpost can ask before it knows whether there is a window. The question moves there then
		here, end := context.WithCancel(ctx)
		if p == nil && !q.Listed {
			go func() {
				select {
				case <-came:
					end()
				case <-here.Done():
				}
			}()
		}
		answer, err := question(here, q)
		moves := here.Err() != nil
		end()
		switch {
		case ctx.Err() != nil:
			return ask.None, nil // it was taken away
		case moves:
			continue
		case err != nil:
			return ask.None, errors.Join(ask.ErrNobody, err)
		}
		return answer, nil
	}
}

// ChooseFolder has the person choose a folder, starting at `from`. `prompt` says what it is for. It gives nothing when they closed it, and when the system has no such question,
// after it said how to change the folder instead.
func (*Desktop) ChooseFolder(ctx context.Context, prompt, from string) (string, error) {
	if from == "" {
		from, _ = os.UserHomeDir()
	}
	chosen, err := chooseFolder(ctx, prompt, from)
	if ctx.Err() != nil {
		return "", nil
	}
	return chosen, err
}

// ChooseLimit has the person choose how many agents run at a time. It gives 0 when they do that in the window, when they closed it, and when the system has
// no such question, after it said how to change the limit instead.
func (d *Desktop) ChooseLimit(ctx context.Context, now int, choices []int) (int, error) {
	if p, _ := d.inWindow(); p != nil && p.comes(window.Open{Limit: true}) == nil {
		return 0, nil
	}
	chosen, err := chooseLimit(ctx, now, choices)
	if ctx.Err() != nil {
		return 0, nil
	}
	return chosen, err
}

// Open shows an address in the browser of the person.
func (*Desktop) Open(address string) error { return open(address, func(string, ...any) {}) }
