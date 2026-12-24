// Package desktop has the icon with its window, or with a menu where that can't open, and asks the person in the window or with what the system has.
package desktop

import (
	"context"
	"errors"
	"os"
	"sync/atomic"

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

	panel atomic.Pointer[panel] // while the window works
}

// Screen gives the variables with which a program finds the screen, or nil when there is none.
func Screen() []string { return screen() }

// Missing says why there is no icon. It is empty when there is one.
func (*Desktop) Missing() string { return missing() }

// Ask shows the question in the window. Without that, and for one that the window has in its list, it is a notification on Linux, which leaves the keyboard
// alone, and on the others a small dialog of the system.
func (d *Desktop) Ask(ctx context.Context, q ask.Question) (ask.Answer, error) {
	if p := d.panel.Load(); p != nil && !q.Listed {
		if answer, shown := p.ask(ctx, q); shown {
			return answer, nil
		}
	}
	answer, err := question(ctx, q)
	if ctx.Err() != nil {
		return ask.None, nil // it was taken away
	}
	if err != nil {
		return ask.None, errors.Join(ask.ErrNobody, err)
	}
	return answer, nil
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
	if p := d.panel.Load(); p != nil && p.comes(window.Open{Limit: true}) == nil {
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
