// Package menu says what is in the menu of the icon. It only has words and what pressing them does, so it is the same on every system and can be
// tested without a desktop.
package menu

import (
	"fmt"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Item is one entry, or a line between entries.
type Item struct {
	Text   string
	Line   bool
	Gray   bool // can't be pressed
	Hidden bool
	// Choice says that it can have a check mark, and Chosen that it has one.
	Choice, Chosen bool
	Press          Press
	Items          []Item // of its submenu
}

// Do is what pressing an entry does.
type Do string

const (
	Nothing  Do = ""
	OpenChat Do = "open-chat"
	OpenPage Do = "open-page"
	AddSite  Do = "add-site"
	AskAgain Do = "ask-again"
	Set      Do = "set"
	StopAll  Do = "stop-all"
	LogIn    Do = "log-in"
	LogOut   Do = "log-out"
	Quit     Do = "quit"
	// ChooseFolder asks for the folder of a product.
	ChooseFolder Do = "choose-folder"
	// AskProducts brings the questions about connecting to a product back.
	AskProducts Do = "ask-products"
)

// Press is what an entry does, and with what.
type Press struct {
	Do      Do
	Chat    string // for OpenChat
	Start   string // for AskAgain and OpenPage
	Site    string // for AddSite
	Product string // for ChooseFolder
	// For Set: the flag of a permission, or "sandbox".
	Flag, Value string
}

// Chats is how many fit in the menu. It is the most agents that the settings allow.
const Chats = protocol.MaxAgentLimit

// longest is how many characters of a name are in the menu.
const longest = 40

// Of gives the menu. It always has the same entries in the same places, and hides what isn't there now: on some systems entries can't be added in
// the middle.
func Of(s control.State) []Item {
	off := s.Link.State == link.LoggedOut
	menu := []Item{{Text: Head(s), Gray: true}, trouble(s), {Text: "Log in", Gray: s.Ending, Hidden: !off, Press: Press{Do: LogIn}}, products(s, off)}
	for i := range Chats {
		if i < len(s.Agents) {
			menu = append(menu, chat(s.Agents[i]), page(s.Agents[i], s.Ending))
		} else {
			menu = append(menu, Item{Hidden: true}, Item{Hidden: true})
		}
	}
	return append(menu,
		Item{Line: true},
		Item{Text: "Permissions", Gray: s.Broken != "" || s.Ending, Items: permissions(s)},
		folders(s, off),
		refused(s),
		Item{Text: "Stop all agents", Gray: len(s.Agents) == 0 || s.Ending, Hidden: off, Press: Press{Do: StopAll}},
		Item{Text: "Log out " + short(s.Settings.Account), Gray: s.Ending, Hidden: off, Press: Press{Do: LogOut}},
		Item{Text: "Quit Outpost", Gray: s.Ending, Press: Press{Do: Quit}},
	)
}

// Agents counts those that are here. A chat that waits to be approved has none yet.
func Agents(s control.State) (all, working int) {
	for _, a := range s.Agents {
		if a.State != protocol.Waiting {
			all++
		}
		if a.Working {
			working++
		}
	}
	return all, working
}

// Head is the first line, such as "3 agents, 2 working".
func Head(s control.State) string {
	all, working := Agents(s)
	switch {
	case s.Ending:
		return "Stopping…"
	case s.Link.State == link.LoggedOut:
		return "Not logged in"
	case all == 0:
		return "No agents"
	}
	text := count(all, "agent")
	if working == 0 {
		return text + ", none working"
	}
	return fmt.Sprintf("%s, %d working", text, working)
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// trouble is the second line, which is only there when something isn't as usual.
func trouble(s control.State) Item {
	text := ""
	switch {
	case s.Ending:
	case s.Broken != "":
		text = "The settings are broken, so no agent starts"
	case s.Link.State == link.LoggedOut:
		text = s.Notice
	case s.Link.State == link.Connecting:
		text = "Connecting"
	case s.Link.State == link.Pausing:
		text = "Not connected, trying again"
	case s.Link.State == link.TooOld:
		text = "Not connected: there is a newer version"
	}
	return Item{Text: text, Gray: true, Hidden: text == ""}
}

func chat(a control.Agent) Item {
	if a.By != "" {
		return theirs(a)
	}
	name := a.Name
	if name == "" {
		name = "New chat in " + a.Product
	}
	press, state := Press{Do: OpenChat, Chat: a.Chat}, "listening"
	switch {
	case a.State == protocol.Waiting:
		press, state = Press{Do: AskAgain, Start: a.Start}, "waits for you"
	case a.State == protocol.Starting:
		state = "starting"
	case a.Asks > 0 || a.Needs == protocol.Safeguard:
		state = "asks you"
	case a.Needs == protocol.UsageLimit:
		state = "at the usage limit"
	case a.Needs != "":
		state = "needs you"
	case a.Working:
		state = "working"
	}
	return Item{Text: fmt.Sprintf("%s (%s)", short(name), state), Press: press}
}

// theirs is an agent of someone else. It only says how that is doing, and there is no chat to open.
func theirs(a control.Agent) Item {
	item, state := Item{Gray: true}, "listening"
	switch {
	case a.State == protocol.Waiting:
		item, state = Item{Press: Press{Do: AskAgain, Start: a.Start}}, "waits for you"
	case a.State == protocol.Starting:
		state = "starting"
	case len(a.Yours) > 0:
		item, state = Item{Press: Press{Do: AskAgain, Start: a.Start}}, "asks you"
	case a.Needs == protocol.UsageLimit:
		state = "at the usage limit"
	case a.Asks > 0 || a.Needs != "":
		state = "waits for an answer"
	case a.Working:
		state = "working"
	}
	item.Text = fmt.Sprintf("%s’s agent (%s)", short(a.By), state)
	return item
}

// page is under the chat that it belongs to.
func page(a control.Agent, ending bool) Item {
	return Item{Text: "   Open page", Gray: ending, Hidden: !a.Page, Press: Press{Do: OpenPage, Start: a.Start}}
}

// longestFolder is how many characters of the folder are in the menu.
const longestFolder = 60

// products is there while the person has to decide about one.
func products(s control.State, off bool) Item {
	open := slices.DeleteFunc(slices.Clone(s.Open), func(j control.Joining) bool { return j.Refused })
	item := Item{Gray: s.Ending, Hidden: off || len(open) == 0, Press: Press{Do: AskProducts}}
	switch {
	case len(open) == 0:
	case len(open) > 1:
		item.Text = fmt.Sprintf("%d products wait for your answer", len(open))
	case open[0].Connected:
		item.Text = fmt.Sprintf("Let others use this computer for %s?", short(open[0].Name))
	default:
		item.Text = fmt.Sprintf("Connect this computer to %s?", short(open[0].Name))
	}
	return item
}

// folders has the one of each product. Pressing one asks for another.
func folders(s control.State, off bool) Item {
	menu := Item{Text: "Folders", Gray: s.Broken != "" || s.Ending, Hidden: off || len(s.Settings.Products) == 0 && s.Settings.CommonFolder == "",
		Items: []Item{
			{Text: "Press one to choose another folder", Gray: true},
			// A CloudReady from before there were folders for products
			{Text: "All products: " + path(s.Settings.CommonFolder), Hidden: len(s.Settings.Products) > 0, Press: Press{Do: ChooseFolder}},
		}}
	for i := range protocol.MaxProducts {
		item := Item{Hidden: true}
		if i < len(s.Settings.Products) {
			p := s.Settings.Products[i]
			folder, own := s.Settings.FolderOf(p.ID)
			item = Item{Text: short(p.Name) + ": " + path(folder), Press: Press{Do: ChooseFolder, Product: p.ID}}
			if others := len(s.Settings.Common()) - 1; !own && others > 0 {
				item.Text += ", with " + count(others, "other product")
			}
		}
		menu.Items = append(menu.Items, item)
	}
	return menu
}

// path is a folder. What is too long loses its start, because the end of a path says more.
func path(folder string) string {
	if folder == "" {
		return "none yet"
	}
	text := settings.Show(folder)
	if all := []rune(text); len(all) > longestFolder {
		text = "…" + string(all[len(all)-longestFolder+1:])
	}
	return text
}

// refused has the websites that agents couldn't open. A name is always there in full: the start of one says nothing about whose it is.
func refused(s control.State) Item {
	menu := Item{Text: "Refused websites", Gray: s.Broken != "" || s.Ending, Hidden: true, Items: []Item{{Text: "Press one to add it to the list", Gray: true}}}
	for _, name := range s.Refused {
		menu.Hidden = menu.Hidden && name == ""
		menu.Items = append(menu.Items, Item{Text: "Add " + name, Hidden: name == "", Press: Press{Do: AddSite, Site: name}})
	}
	return menu
}

func short(name string) string {
	if all := []rune(name); len(all) > longest {
		return string(all[:longest-1]) + "…"
	}
	return name
}

func permissions(s control.State) []Item {
	agents := []Item{{Text: "What agents may do", Gray: true}}
	box := []Item{{Line: true}, {Text: "Sandbox", Gray: true}, sandbox(s)}
	for _, c := range settings.Choices {
		now := c.Get(s.Settings)
		item := Item{Text: c.Menu + ": " + c.Word(now), Hidden: idle(s, c)}
		for _, value := range c.Values {
			item.Items = append(item.Items, Item{Text: c.Word(value), Choice: true, Chosen: value == now, Press: Press{Do: Set, Flag: c.Flag, Value: string(value)}})
		}
		if c.InSandbox() {
			item.Gray = s.Sandbox != protocol.SandboxOn
			box = append(box, item)
		} else {
			agents = append(agents, item)
		}
	}
	earlier := 0
	for _, a := range s.Agents {
		if a.Earlier {
			earlier++
		}
	}
	keep := " that runs keeps its earlier ones"
	if earlier > 1 {
		keep = " that run keep their earlier ones"
	}
	return append(append(agents, box...),
		Item{Line: true},
		Item{Text: "To open a login for deploying, run: outpost logins", Gray: true, Hidden: !lacks(s)},
		Item{Text: "Changes count for agents that start from now on", Gray: true},
		Item{Text: count(earlier, "agent") + keep, Gray: true, Hidden: earlier == 0},
	)
}

// idle says that a choice is about something that isn't there now: agents of others, or a login that is open.
func idle(s control.State, c settings.Choice) bool {
	switch c.Flag {
	case "others-push-main", "others-deploy":
		return !slices.ContainsFunc(s.Settings.Products, func(p settings.Product) bool { return p.Others == protocol.Yes })
	case "chat-logins":
		return !s.Settings.NeedsLogins() || len(s.Settings.Logins) == 0
	}
	return false
}

// lacks says whether agents may deploy, but have no login for it. A menu has no place to type a path, so it can only name the command.
func lacks(s control.State) bool {
	return s.Sandbox == protocol.SandboxOn && s.Settings.NeedsLogins() && len(s.Settings.Logins) == 0
}

func sandbox(s control.State) Item {
	item := Item{Text: "Sandbox: On"}
	switch s.Sandbox {
	case protocol.SandboxOff:
		item.Text = "Sandbox: Off"
	case protocol.SandboxNone:
		item.Text, item.Gray = "No sandbox on this system", true
	}
	for _, one := range []struct {
		text  string
		value protocol.Sandbox
	}{{"On", protocol.SandboxOn}, {"Off", protocol.SandboxOff}} {
		item.Items = append(item.Items, Item{Text: one.text, Choice: true, Chosen: s.Sandbox == one.value,
			Press: Press{Do: Set, Flag: "sandbox", Value: string(one.value)}})
	}
	return item
}

// Change makes the change of a Set.
func Change(s *settings.Settings, p Press) error {
	if p.Flag == "sandbox" {
		return s.SetSandbox(p.Value)
	}
	for _, c := range settings.Choices {
		if c.Flag == p.Flag {
			return c.Set(s, p.Value)
		}
	}
	return fmt.Errorf("there is no setting %q", p.Flag)
}

// Steady keeps what was shown while Outpost connects anew. Otherwise the icon would blink at each try, and at each changed permission.
func Steady(before, now link.Status) link.Status {
	if now.State == link.Connecting && before.State != "" && before.State != link.LoggedOut {
		return before
	}
	return now
}

// Address is where CloudReady shows a chat. See "Opening a chat" in PROTOCOL.md.
func Address(server, chat string) string { return server + "/app/chats/" + chat }
