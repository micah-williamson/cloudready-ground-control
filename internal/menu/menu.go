// Package menu says what is in the menu of the icon. It only has words and what pressing them does, so it is the same on every system and can be
// tested without a desktop. What there is to see and to do comes from view, as for the window.
package menu

import (
	"fmt"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// Item is one entry, or a line between entries.
type Item struct {
	// Key is its own among those beside it. An entry with the same Key is the same one later, with other words. One for an agent has the id of that in it,
	// so an entry never becomes one for another agent.
	Key   string
	Text  string
	Line  bool
	Gray  bool // can't be pressed
	Press view.Action
	Items []Item // of its submenu
}

const (
	// longest is how many characters of a name are in the menu.
	longest = 40
	// wide is how many characters a line of a question has, and most how many lines a command. A menu that is larger doesn't fit on some screens.
	wide = 70
	most = 10
)

// OpenWindow opens the window of Outpost. Only the menu has it.
const OpenWindow view.Do = "open-window"

// Of gives the menu. It is only there where a click on the icon can't open the window, so it has that, what needs the person, and the two ways to end it
// all. Everything else is in the window, and settings have commands too.
func Of(v view.State) []Item {
	menu := list{{Key: "window", Text: "Open Outpost", Press: view.Action{Do: OpenWindow}}}
	if len(v.Joining)+len(v.Needs) > 0 {
		menu.line("needs")
		if len(v.Joining) == 1 {
			menu.add(Item{Key: "joining", Text: v.Joining[0].Title, Gray: v.Ending, Press: view.Action{Do: view.AskProducts}})
		} else if len(v.Joining) > 1 {
			menu.add(Item{Key: "joining", Text: fmt.Sprintf("%d products wait for your answer", len(v.Joining)), Gray: v.Ending, Press: view.Action{Do: view.AskProducts}})
		}
		for _, a := range v.Needs {
			menu.add(agent(a, v.Ending))
		}
	}
	menu.line("end")
	if !v.Off {
		menu.add(Item{Key: "stop-all", Text: "Stop all agents", Gray: v.Agents == 0 || v.Ending, Press: view.Action{Do: view.StopAll}})
	}
	menu.add(Item{Key: "quit", Text: "Quit Outpost", Gray: v.Ending, Press: view.Action{Do: view.Quit}})
	return menu
}

type list []Item

func (l *list) add(items ...Item)     { *l = append(*l, items...) }
func (l *list) gray(key, text string) { l.add(Item{Key: key, Text: text, Gray: true}) }
func (l *list) line(key string)       { l.add(Item{Key: "line " + key, Line: true}) }

// Head is what the icon says when the mouse is on it, such as "office-desktop: 3 of 6 agents, 2 working".
func Head(v view.State) string {
	switch {
	case v.Ending:
		return short(v.Name) + ": Stopping…"
	case v.Off:
		return short(v.Name) + ": Logged out"
	}
	return short(v.Name) + ": " + v.Count
}

func agent(a view.Agent, ending bool) Item {
	var in list
	for i, q := range a.Questions {
		if i > 0 {
			in.line(q.ID)
		}
		in.add(question(q)...)
	}
	if len(a.Questions) > 0 && (a.Chat || a.Page || !a.Waits) {
		in.line("agent")
	}
	if a.Chat {
		in.add(Item{Key: "chat", Text: "Open chat", Press: view.Action{Do: view.OpenChat, ID: a.ID}})
	}
	if a.Page {
		in.add(Item{Key: "page", Text: "Open page", Press: view.Action{Do: view.OpenPage, ID: a.ID}})
	}
	if !a.Waits {
		in.add(Item{Key: "stop", Text: "Stop this agent", Press: view.Action{Do: view.Stop, ID: a.ID}})
	}
	return Item{Key: "agent " + a.ID, Text: fmt.Sprintf("%s (%s)", short(a.Name), a.Short), Gray: ending, Items: in}
}

// question has all that the person needs for the answer. A command that is too long for a menu can only be allowed where all of it is.
func question(q view.Question) []Item {
	var in list
	lines := func(what string, all []string) {
		for i, line := range all {
			in.gray(fmt.Sprint(what, " ", i, " ", q.ID), line)
		}
	}
	lines("title", wrap(q.Title))
	lines("text", wrap(q.Text))
	exact := ask.Visible(q.Exact)
	command := wrap(exact)
	whole := q.Exact == "" || ask.Fits(exact) && len(command) <= most
	if whole {
		if q.Exact != "" {
			lines("exact", command)
		}
		in.add(Item{Key: "yes " + q.ID, Text: q.Yes, Press: view.Action{Do: view.Answer, ID: q.ID, Value: view.Yes}})
	} else {
		in.add(Item{Key: "asks " + q.ID, Text: "See the whole command in CloudReady", Press: view.Action{Do: view.OpenAsks, ID: q.ID}})
	}
	in.add(Item{Key: "no " + q.ID, Text: q.No, Press: view.Action{Do: view.Answer, ID: q.ID, Value: view.No}})
	return in
}

// wrap makes lines that aren't too wide. Nothing gets lost: where there is no space to break at, it breaks in the middle of a word.
func wrap(text string) []string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		rest := []rune(line)
		for len(rest) > wide {
			at := wide
			for i := wide; i > wide/2; i-- {
				if rest[i-1] == ' ' {
					at = i
					break
				}
			}
			lines, rest = append(lines, string(rest[:at])), rest[at:]
		}
		lines = append(lines, string(rest))
	}
	return lines
}

func short(name string) string {
	if all := []rune(name); len(all) > longest {
		return string(all[:longest-1]) + "…"
	}
	return name
}

// Steady keeps what was shown while Outpost connects anew. Otherwise the icon would blink at each try, and at each changed permission.
func Steady(before, now link.Status) link.Status {
	if now.State == link.Connecting && before.State != "" && before.State != link.LoggedOut {
		return before
	}
	return now
}

// Stay says which of the entries on the screen can stay where they are when these become others, by their keys: as many as possible, in the same order.
// All others are taken away, and made anew at their place.
func Stay(before, now []string) map[string]bool {
	// The longest list of keys that both have in this order. Menus are short, so it can look at all pairs
	length := make([][]int, len(before)+1)
	for i := range length {
		length[i] = make([]int, len(now)+1)
	}
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(now) - 1; j >= 0; j-- {
			if before[i] == now[j] {
				length[i][j] = length[i+1][j+1] + 1
			} else {
				length[i][j] = max(length[i+1][j], length[i][j+1])
			}
		}
	}
	stay := map[string]bool{}
	for i, j := 0, 0; i < len(before) && j < len(now); {
		switch {
		case before[i] == now[j]:
			stay[before[i]] = true
			i, j = i+1, j+1
		case length[i+1][j] >= length[i][j+1]:
			i++
		default:
			j++
		}
	}
	return stay
}
