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
	// Listed says that it is about an agent, so the window of Outpost has it among what needs the person, with the same answers. It doesn't come up for it.
	Listed bool
	// ID is that of the question in the list, so that the window can open at it.
	ID string
	// Exact says that a command is in Text. Nobody can say Yes to it where a part of that could be missing.
	Exact bool
	// Folder is there for a question about one: the same that is in Text, by its parts, for the window. Other is the way to another folder then.
	Folder *Folder
	// Items is a list to choose from, such as the projects that move. Yes counts for what is chosen in it then.
	Items *Items
}

// Items are things that the person can choose or leave out in the window. Where nobody can choose, Yes is for those that are chosen at first, so the Text of the
// question has their names.
type Items struct {
	Text string // above the list, in place of that Text
	// Yes is the start of what the button says when it can also say how many: "Move" for "Move 2 projects".
	Yes  string
	Note string // below the list
	List []Item
}

// Item is one of them. After a Yes, Chosen says what the person chose.
type Item struct {
	Name, About string
	Chosen      bool
}

// Folder is one that is suggested.
type Folder struct {
	Text string // what it is for
	Path string // as people see it
	Says string // what is in it
	// Wrong is why the one that was chosen before can't be used.
	Wrong string
}

type pressed struct{}

// Pressed marks what follows from something that the person pressed just now, such as which projects move after they chose another folder. A question of that
// comes where they pressed it, and any other one doesn't.
func Pressed(ctx context.Context) context.Context { return context.WithValue(ctx, pressed{}, true) }

// WasPressed says whether it is marked like that.
func WasPressed(ctx context.Context) bool { return ctx.Value(pressed{}) != nil }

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
