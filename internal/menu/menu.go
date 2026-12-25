// Package menu says what is in the menu of the icon. It only has words and what pressing them does, so it is the same on every system and can be
// tested without a desktop. What there is to see and to do comes from view, as for the window.
package menu

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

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
	// lineLimit is how many lines agents and the names of their products can have in the menu itself, and withMore how many when that isn't enough for all. A
	// GNOME screen with 768 pixels has room for 20 lines, and the submenu that is open needs some of them.
	lineLimit = 10
	withMore  = 8
)

// OpenSettings opens the window at its settings. Only the menu has it.
const OpenSettings view.Do = "open-settings"

// Of gives the menu. It is only there where a click on the icon can't open the window. On top is what concerns all of Outpost, always at the same place.
// Below that are what holds up all agents, what the person has to answer about a product, and each agent, as one line with a submenu.
func Of(v view.State) []Item {
	menu := list{{Key: "settings", Text: "Outpost settings", Press: view.Action{Do: OpenSettings}}, site(v),
		{Key: "stop-all", Text: "Stop all agents", Gray: v.Agents == 0 || v.Ending, Press: view.Action{Do: view.StopAll}},
		{Key: "quit", Text: "Quit Outpost", Gray: v.Ending, Press: view.Action{Do: view.Quit}}}
	if v.Trouble != nil || len(v.Joining) > 0 {
		menu.line("notes")
	}
	if v.Trouble != nil {
		menu.add(trouble(*v.Trouble))
	}
	if len(v.Joining) == 1 {
		menu.add(Item{Key: "joining", Text: plain(v.Joining[0].Title), Gray: v.Ending, Press: view.Action{Do: view.AskProducts}})
	} else if len(v.Joining) > 1 {
		menu.add(Item{Key: "joining", Text: fmt.Sprintf("%d products wait for your answer", len(v.Joining)), Gray: v.Ending, Press: view.Action{Do: view.AskProducts}})
	}
	menu.agents(v)
	return menu
}

// site opens CloudReady where it shows this Outpost, which is in the settings of each product.
func site(v view.State) Item {
	open := Item{Key: "site", Text: "Open " + v.Site, Press: view.Action{Do: view.OpenSite}}
	if len(v.Here) == 1 {
		open.Key, open.Press.ID = "site "+v.Here[0].ID, v.Here[0].ID
	} else if len(v.Here) > 1 {
		open.Key, open.Press = "sites", view.Action{}
		for _, p := range v.Here {
			open.Items = append(open.Items, Item{Key: "site " + p.ID, Text: short(p.Name), Press: view.Action{Do: view.OpenSite, ID: p.ID}})
		}
	}
	return open
}

// trouble has the same as the window, which can be what doesn't work.
func trouble(t view.Trouble) Item {
	var in list
	for i, line := range wrap(t.Text) {
		in.gray(fmt.Sprint("text ", i), line)
	}
	if t.Do != "" {
		in.add(Item{Key: string(t.Do), Text: t.Label, Press: view.Action{Do: t.Do}})
	}
	return Item{Key: "trouble", Text: t.Title, Items: in}
}

type listed struct {
	view.Agent
	needs bool
}

// agents adds all of them under the names of their products, what needs the person first. Those that don't fit on a small screen are in a submenu, because
// GNOME can't scroll a menu, only what is in a submenu. What needs the person is the last to go there.
func (l *list) agents(v view.State) {
	var all []listed
	for _, a := range v.Needs {
		all = append(all, listed{a, true})
	}
	for _, p := range v.Products {
		for _, a := range p.Agents {
			all = append(all, listed{a, false})
		}
	}
	fit := fits(all, lineLimit)
	if fit < len(all) {
		fit = fits(all, withMore)
	}
	here := byProduct(all[:fit])
	for i, a := range here {
		if i == 0 || a.Product != here[i-1].Product {
			l.line("product " + a.Product)
			l.gray("product "+a.Product, short(a.Product))
		}
		l.add(agent(a.Agent, v))
	}
	if fit < len(all) {
		l.line("more")
		l.add(more(byProduct(all[fit:]), v))
	}
}

// fits says how many of the first ones have room in so many lines, with the names of their products.
func fits(all []listed, lines int) int {
	products := map[string]bool{}
	for i, a := range all {
		products[a.Product] = true
		if i+1+len(products) > lines {
			return i
		}
	}
	return len(all)
}

// byProduct gives them as they are in the menu. A product where something needs the person comes before the others.
func byProduct(all []listed) []listed {
	needs := map[string]int{}
	for _, a := range all {
		if a.needs {
			needs[a.Product] = 1
		}
	}
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b listed) int {
		return cmp.Or(needs[b.Product]-needs[a.Product], view.ByName(a.Product, b.Product), strings.Compare(a.Product, b.Product))
	})
	return all
}

// more has the others. What can be done with each is right below its name: GNOME shows nothing of a submenu that is in one that scrolls.
func more(all []listed, v view.State) Item {
	var in list
	needs := 0
	for i, a := range all {
		if a.needs {
			needs++
		}
		one := agent(a.Agent, v)
		if i > 0 {
			in.line(one.Key)
		}
		in.gray(one.Key, short(a.Product)+": "+one.Text)
		for _, item := range one.Items {
			item.Key, item.Gray = one.Key+" "+item.Key, item.Gray || one.Gray
			in.add(item)
		}
	}
	text := view.Number(len(all), "more agent")
	if needs == 1 {
		text += " (1 needs you)"
	} else if needs > 1 {
		text += fmt.Sprintf(" (%d need you)", needs)
	}
	return Item{Key: "more", Text: text, Items: in}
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

func agent(a view.Agent, v view.State) Item {
	var in list
	for i, q := range a.Questions {
		if i > 0 {
			in.line(q.ID)
		}
		in.add(question(a, q)...)
	}
	if len(a.Questions) > 0 && (a.Chat || a.Page || !a.Waits) {
		in.line("agent")
	}
	if a.Chat {
		in.add(Item{Key: "chat", Text: "Open chat in " + v.Site, Press: view.Action{Do: view.OpenChat, ID: a.ID}})
	}
	if a.Page {
		in.add(Item{Key: "page", Text: "Open page", Press: view.Action{Do: view.OpenPage, ID: a.ID}})
	}
	if a.Lost {
		in.add(Item{Key: "seen", Text: "Remove from this list", Press: view.Action{Do: view.Seen, ID: a.ID}})
	} else if !a.Waits {
		in.add(Item{Key: "stop", Text: "Stop this agent", Press: view.Action{Do: view.Stop, ID: a.ID}})
	}
	return Item{Key: "agent " + a.ID, Text: fmt.Sprintf("%s (%s)", short(a.Name), a.Short), Gray: v.Ending, Items: in}
}

// question has all that the person needs for the answer. A command that is too long for a menu can only be allowed where all of it is.
func question(a view.Agent, q view.Question) []Item {
	var in list
	lines := func(what string, all []string) {
		for i, line := range all {
			in.gray(fmt.Sprint(what, " ", i, " ", q.ID), line)
		}
	}
	title := q.Title
	if wants, ok := strings.CutPrefix(title, a.Name+" wants"); ok { // the line above says who
		title = "Wants" + wants
	}
	lines("title", wrap(plain(title)))
	for i, text := range strings.Split(q.Text, "\n") {
		lines(fmt.Sprint("text ", i), wrap(plain(text)))
	}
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

// plain is a name, or a text with names in it, as one line that reads as it is written: they come from outside, and could look like other entries otherwise.
// A command has ask.Visible for that.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r):
			return ' '
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, text)
}

func short(name string) string {
	name = plain(name)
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
