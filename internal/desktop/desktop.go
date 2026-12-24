// Package desktop has the icon with its menu, and asks the person with what the system has for that. It has no window of its own.
package desktop

import (
	"context"
	"errors"
	"os"

	"github.com/oknormal/cloudready-outpost/internal/ask"
)

const name = "Outpost"

// folderPrompt is what the folder question of the system says.
const folderPrompt = "Choose the folder that agents of all your products work in"

// What the question about the agent limit says.
const (
	limitTitle = "Agent limit"
	limitText  = "How many agents run at a time on this computer, those of others with them. None is stopped when there are more."
)

// Desktop is the one of the person who is logged in to this computer.
type Desktop struct{}

// Screen gives the variables with which a program finds the screen, or nil when there is none.
func Screen() []string { return screen() }

// Missing says why there is no icon. It is empty when there is one.
func (Desktop) Missing() string { return missing() }

// Ask shows the question. On Linux it is a notification, which leaves the keyboard alone, and on the others a small dialog of the system.
func (Desktop) Ask(ctx context.Context, q ask.Question) (ask.Answer, error) {
	answer, err := question(ctx, q)
	if ctx.Err() != nil {
		return ask.None, nil // it was taken away
	}
	if err != nil {
		return ask.None, errors.Join(ask.ErrNobody, err)
	}
	return answer, nil
}

// ChooseFolder has the person choose a folder, starting at `from`. It gives nothing when they closed it, and when the system has no such question,
// after it said how to change the folder instead.
func (Desktop) ChooseFolder(ctx context.Context, from string) (string, error) {
	if from == "" {
		from, _ = os.UserHomeDir()
	}
	chosen, err := chooseFolder(ctx, from)
	if ctx.Err() != nil {
		return "", nil
	}
	return chosen, err
}

// ChooseLimit has the person choose how many agents run at a time. It gives 0 when they closed it, and when the system has no such question, after it said
// how to change the limit instead.
func (Desktop) ChooseLimit(ctx context.Context, now int, choices []int) (int, error) {
	chosen, err := chooseLimit(ctx, now, choices)
	if ctx.Err() != nil {
		return 0, nil
	}
	return chosen, err
}

// Open shows an address in the browser of the person.
func (Desktop) Open(address string) error { return open(address, func(string, ...any) {}) }
