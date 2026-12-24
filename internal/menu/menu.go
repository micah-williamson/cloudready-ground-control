// Package menu says what is in the menu of the icon. It only has words and what pressing them does, so it is the same on every system and can be
// tested without a desktop. What there is to see and to do comes from view, as for the window.
package menu

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// Item is one entry, or a line between entries.
type Item struct {
	// Key is its own among those beside it. An entry with the same Key is the same one later, with other words. One for an agent has the id of that in it,
	// so an entry never becomes one for another agent.
	Key  string
	Text string
	Line bool
	Gray bool // can't be pressed
	// Choice says that it can have a check mark, and Chosen that it has one.
	Choice, Chosen bool
	Press          view.Action
	Items          []Item // of its submenu
}

const (
	// longest is how many characters of a name are in the menu, and longestFolder how many of a folder.
	longest       = 40
	longestFolder = 60
	// wide is how many characters a line of a question has, and most how many lines a command. A menu that is larger doesn't fit on some screens.
	wide = 70
	most = 10
)

// Of gives the menu.
func Of(v view.State) []Item {
	locked := v.Settings.Locked
	menu := list{{Key: "head", Text: Head(v), Gray: true}}
	if t := v.Trouble; t != nil {
		text := t.Title
		if t.Do == view.LogIn {
			text = t.Text // the code is in it
		}
		menu.gray("trouble", text)
		if t.Do != "" {
			menu.add(Item{Key: "helps", Text: t.Label, Press: view.Action{Do: t.Do}})
		}
	} else if v.Status.Text == "Connecting" {
		menu.gray("trouble", v.Status.Text)
	}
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
	if len(v.Products) > 0 {
		menu.line("products")
		for _, p := range v.Products {
			menu.add(Item{Key: "product " + p.Name, Text: short(p.Name), Gray: true})
			for _, a := range p.Agents {
				menu.add(agent(a, v.Ending))
			}
		}
	}
	menu.line("site")
	if len(v.Terminals) > 0 {
		menu.add(terminals(v))
	}
	menu.add(Item{Key: "site", Text: "Open CloudReady", Press: view.Action{Do: view.OpenSite}})
	menu.line("settings")
	menu.add(
		Item{Key: "limit", Text: fmt.Sprintf("Agent limit: %d", v.Settings.Limit), Gray: locked, Items: limits(v.Settings)},
		Item{Key: "permissions", Text: "Permissions", Gray: locked, Items: permissions(v.Settings)},
	)
	if len(v.Settings.Others.Settings) > 0 {
		menu.add(Item{Key: "others", Text: "Agents of others", Gray: locked, Items: group(v.Settings.Others)})
	}
	if !v.Off && len(v.Settings.Folders) > 0 {
		menu.add(Item{Key: "folders", Text: "Folders", Gray: locked, Items: folders(v.Settings)})
	}
	if len(v.Settings.Refused) > 0 {
		menu.add(refused(v.Settings))
	}
	menu.line("end")
	if !v.Off {
		menu.add(
			Item{Key: "stop-all", Text: "Stop all agents", Gray: v.Agents == 0 || v.Ending, Press: view.Action{Do: view.StopAll}},
			Item{Key: "log-out", Text: "Log out " + short(v.Settings.Account), Gray: v.Ending, Press: view.Action{Do: view.LogOut}},
		)
	}
	menu.add(Item{Key: "quit", Text: "Quit Outpost", Gray: v.Ending, Press: view.Action{Do: view.Quit}})
	return menu
}

type list []Item

func (l *list) add(items ...Item)     { *l = append(*l, items...) }
func (l *list) gray(key, text string) { l.add(Item{Key: key, Text: text, Gray: true}) }
func (l *list) line(key string)       { l.add(Item{Key: "line " + key, Line: true}) }

// Head is the first line, such as "office-desktop: 3 of 6 agents, 2 working".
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
	if a.Lost {
		in.add(Item{Key: "seen", Text: "Don’t show this any more", Press: view.Action{Do: view.Seen, ID: a.ID}})
	} else if !a.Waits {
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

// terminals has the agents that run in terminals. They have no names here, because only CloudReady knows their chats.
func terminals(v view.State) Item {
	in := list{{Key: "about", Text: "Move the chat of an agent to Outpost, once it has finished its task", Gray: true}}
	for _, t := range v.Terminals {
		text := "In " + shortFolder(t.Folder)
		if t.Asked {
			text += " (moves when it is ready)"
		}
		in.add(Item{Key: t.ID, Text: text, Press: view.Action{Do: view.Migrate, ID: t.ID}})
	}
	return Item{Key: "terminals", Text: fmt.Sprintf("Migrate terminal agents (%d)", len(v.Terminals)), Gray: v.Ending, Items: in}
}

func limits(s view.Settings) []Item {
	in := list{{Key: "about", Text: "How many agents run at a time", Gray: true}}
	for _, n := range s.Limits {
		value := strconv.Itoa(n)
		in.add(Item{Key: value, Text: value, Choice: true, Chosen: n == s.Limit, Press: view.Action{Do: view.Limit, Value: value}})
	}
	return in
}

func permissions(s view.Settings) []Item {
	in := list{{Key: "about", Text: "What agents may do", Gray: true}}
	in.add(choices(s.Permissions)...)
	in.line("sandbox")
	in.gray("about sandbox", "Sandbox")
	in.add(choices(s.Sandbox)...)
	in.line("notes")
	if r := s.Restart; r != nil {
		in.gray("earlier", r.Title)
		in.add(Item{Key: "restart", Text: r.Label, Press: view.Action{Do: view.Restarts}})
	}
	return append(in, notes(slices.Concat(s.Permissions.Notes, s.Sandbox.Notes))...)
}

func group(g view.Group) []Item { return append(choices(g), notes(g.Notes)...) }

func choices(g view.Group) []Item {
	var in list
	for _, one := range g.Settings {
		item := Item{Key: one.ID, Text: one.Label + ": " + one.Word, Gray: one.Gray}
		for _, value := range one.Values {
			item.Items = append(item.Items, Item{Key: value.Value, Text: value.Word, Choice: true, Chosen: value.Value == one.Value,
				Press: view.Action{Do: view.Set, ID: one.ID, Value: value.Value}})
		}
		in.add(item)
	}
	return in
}

func notes(all []string) []Item {
	var in list
	for i, note := range all {
		in.gray(fmt.Sprint("note ", i), note)
	}
	return in
}

// folders has the one of each product.
func folders(s view.Settings) []Item {
	in := list{{Key: "about", Text: "Press one to choose another folder", Gray: true}}
	for _, f := range s.Folders {
		name, path := short(f.Name), "none yet"
		if f.ID == "" {
			name = "All products"
		}
		if f.Path != "" {
			path = shortFolder(f.Path)
		}
		if f.With > 0 {
			path += ", with " + view.Number(f.With, "other product")
		}
		in.add(Item{Key: "product " + f.ID, Text: name + ": " + path, Press: view.Action{Do: view.ChooseFolder, ID: f.ID}})
	}
	if len(s.Moves) > 0 {
		in.line("moves")
		for _, m := range s.Moves {
			in.add(Item{Key: "undo " + m.ID, Text: "Move the projects of " + short(m.Name) + " back to " + shortFolder(m.From), Press: view.Action{Do: view.UndoMove, ID: m.ID}})
		}
	}
	return in
}

// refused has the websites that agents couldn't open. A name is always there in full: the start of one says nothing about whose it is.
func refused(s view.Settings) Item {
	in := list{{Key: "about", Text: "Press one to add it to the list", Gray: true}}
	for _, name := range s.Refused {
		in.add(Item{Key: "add " + name, Text: "Add " + name, Press: view.Action{Do: view.AddSite, ID: name}})
	}
	return Item{Key: "refused", Text: "Refused websites", Gray: s.Locked, Items: in}
}

func short(name string) string {
	if all := []rune(name); len(all) > longest {
		return string(all[:longest-1]) + "…"
	}
	return name
}

// shortFolder leaves out the start of a long path, because its end says more.
func shortFolder(path string) string {
	if all := []rune(path); len(all) > longestFolder {
		return "…" + string(all[len(all)-longestFolder+1:])
	}
	return path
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
