// Package ask puts a question with two or three buttons to the person who is at this computer.
package ask

import (
	"context"
	"errors"
)

// Question is what the person sees. Text can have names in it that come from CloudReady: show them as text, never as markup.
type Question struct {
	Title string
	Text  string
	Yes   string // what the button says that goes on, such as "Connect"
	No    string
	// Other is a third button, such as "Only for me". Without it there are two.
	Other string
}

type Answer int

const (
	// None: it was closed, or the time was over. It is never a yes.
	None Answer = iota
	Yes
	No
	Other
)

// Person can be asked.
type Person interface {
	// Ask shows the question and waits for the answer. When ctx ends, it takes the question away and gives None. ErrNobody says that a question
	// can't be shown here. Several can be asked at the same time.
	Ask(ctx context.Context, q Question) (Answer, error)
}

// ErrNobody says that there is nobody to ask this way, such as on a computer without a desktop.
var ErrNobody = errors.New("nobody can be asked here")

// Nobody is a computer without a desktop.
type Nobody struct{}

func (Nobody) Ask(context.Context, Question) (Answer, error) { return None, ErrNobody }

// Either asks the first one that can be asked.
type Either []Person

func (e Either) Ask(ctx context.Context, q Question) (Answer, error) {
	for _, person := range e {
		if answer, err := person.Ask(ctx, q); !errors.Is(err, ErrNobody) {
			return answer, err
		}
	}
	return None, ErrNobody
}
