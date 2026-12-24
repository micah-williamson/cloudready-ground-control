package menu

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

func state(agents ...control.Agent) control.State {
	return control.State{Called: "sam-desktop", Link: link.Status{State: link.Connected}, Settings: known(), Sandbox: protocol.SandboxOn, Agents: agents}
}

func known() settings.Settings {
	s := settings.Defaults()
	s.Account = "sam@example.com"
	home, _ := os.UserHomeDir()
	s.CommonFolder = filepath.Join(home, "dev")
	s.Logins = []string{filepath.Join(home, ".aws")}
	return s
}

func of(s control.State) []Item { return Of(view.Of(s)) }

func runs(name string, working bool) control.Agent {
	return control.Agent{Start: "start_" + name, Chat: "chat_" + name, Name: name, Product: "Shop", State: protocol.Running, Working: working}
}

func noras(asks ...control.Yours) control.Agent {
	return control.Agent{Start: "start_nora", By: "Nora Lindqvist", Product: "Shop", Folder: "~/shop", State: protocol.Running, Yours: asks}
}

func pushes(command string) control.Yours {
	return control.Yours{Request: "request_1", By: "Nora Lindqvist", Product: "Shop", Folder: "~/shop", Permission: protocol.AskedPushMain, Exact: command}
}

// text writes the menu as someone sees it: gray entries in parentheses, a check mark as *, and what is in a submenu further in.
func text(items []Item) string {
	var lines []string
	for _, item := range items {
		line := item.Text
		switch {
		case item.Line:
			line = "---"
		case item.Chosen:
			line = "* " + line
		}
		if item.Gray {
			line = "(" + line + ")"
		}
		lines = append(lines, line)
		if len(item.Items) > 0 {
			lines = append(lines, "  "+strings.ReplaceAll(text(item.Items), "\n", "\n  "))
		}
	}
	return strings.Join(lines, "\n")
}

func same(t *testing.T, got, want string) {
	t.Helper()
	if want = strings.TrimSpace(want); filepath.ToSlash(got) != want {
		t.Errorf("got\n%s\n\nwant\n%s", got, want)
	}
}

// find gives the entry with this text, also in a submenu.
func find(t *testing.T, items []Item, text string) Item {
	t.Helper()
	for _, item := range all(items) {
		if item.Text == text {
			return item
		}
	}
	t.Fatalf("there is no %q", text)
	return Item{}
}

func all(items []Item) []Item {
	var found []Item
	for _, item := range items {
		found = append(append(found, item), all(item.Items)...)
	}
	return found
}

func TestAsDrawn(t *testing.T) {
	s := state(runs("Gift wrapping", true), runs("Console agent, Shop", false))
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Name: "Shop", Folder: filepath.Join(s.Settings.CommonFolder, "shop"), Others: protocol.Yes}}
	s.Terminals = []control.Terminal{{Hash: strings.Repeat("a", 64), Folder: "~/dev/shop"}, {Hash: strings.Repeat("b", 64), Folder: "~/dev/blog", Asked: true}}
	same(t, text(of(s)), `
(sam-desktop: 2 of 6 agents, 1 working)
---
(Shop)
Gift wrapping (working)
  Open chat
  Stop this agent
Console agent, Shop (waiting)
  Open chat
  Stop this agent
---
Migrate terminal agents (2)
  (Move the chat of an agent to Outpost, once it has finished its task)
  In ~/dev/shop
  In ~/dev/blog (moves when it is ready)
Open CloudReady
---
Agent limit: 6
  (How many agents run at a time)
  1
  2
  3
  4
  5
  * 6
  7
  8
  9
  10
  15
  20
  30
  50
Permissions
  (What agents may do)
  Start an agent for a new chat: Allow
    * Allow
    Ask
  Read and edit files in the folder: Allow
    * Allow
    Ask
    Never
  Create branches and commits: Allow
    * Allow
    Ask
    Never
  Push branches and create pull requests: Allow
    * Allow
    Ask
    Never
  Run commands: Allow
    * Allow
    Ask
    Never
  Push to main or master, and merge: Ask
    Allow
    * Ask
    Never
  Deploy or publish: Ask
    Allow
    * Ask
    Never
  Open a login by an answer in a chat: Ask
    * Ask
    Never
  ---
  (Sandbox)
  Sandbox: On
    * On
    Off
  Agent’s internet: Allow
    * Allow
    Only these websites
    Never
  Browser, localhost: Restricted ports
    Never
    * Restricted ports
    Allow all
  Browser, public internet: Ask
    Never
    * Ask
    Allow
  ---
  (Agents that run get a change when you restart them)
Agents of others
  Push to main, and merge: You are asked
    * You are asked
    They are asked
    Never
  Deploy or publish: You are asked
    * You are asked
    They are asked
    Never
  (They never get more than your own agents)
Folders
  (Press one to choose another folder)
  Shop: ~/dev/shop
---
Stop all agents
Log out sam@example.com
Quit Outpost`)
}

// top leaves out the submenus.
func top(s control.State) string {
	items := of(s)
	for i := range items {
		items[i].Items = nil
	}
	return text(items)
}

const rest = "---\nOpen CloudReady\n---\nAgent limit: 6\nPermissions\nFolders\n---\n"

func TestWhatIsGoingOn(t *testing.T) {
	waits := control.Agent{Start: "start_1", Chat: "chat_1", Product: "Shop", State: protocol.Waiting}
	starts := control.Agent{Start: "start_2", Chat: "chat_2", Product: "Shop", State: protocol.Starting}
	asks := runs("Deploy it", true)
	asks.Asks = 1
	blog := runs("Texts", false)
	blog.Product = "Blog"
	const end = "Stop all agents\nLog out sam@example.com\nQuit Outpost"
	same(t, top(state(starts, asks, blog, waits, noras(pushes("git push")))), `(sam-desktop: 5 of 6 agents, 1 working)
---
New chat in Shop (waits for you)
Nora Lindqvist’s agent (asks you)
Deploy it (needs you)
---
(Blog)
Texts (waiting)
(Shop)
New chat in Shop (starting)
`+rest+end)
	same(t, top(state()), "(sam-desktop: No agents)\n"+rest+"(Stop all agents)\nLog out sam@example.com\nQuit Outpost")

	const none = rest + "(Stop all agents)\nLog out sam@example.com\nQuit Outpost"
	for at, line := range map[link.State]string{
		link.Pausing: "(CloudReady can’t be reached)\nTry again now", link.Connecting: "(Connecting)", link.TooOld: "(There is a newer version of Outpost)",
	} {
		s := state()
		s.Link.State = at
		same(t, top(s), "(sam-desktop: No agents)\n"+line+"\n"+none)
	}
	s := state()
	s.Link.State, s.Notice = link.LoggedOut, "The code is KDRT-4821"
	same(t, top(s), "(sam-desktop: Logged out)\n(The code is KDRT-4821)\nLog in\n---\nOpen CloudReady\n---\nAgent limit: 6\nPermissions\n---\nQuit Outpost")
	s = state()
	s.Broken = "a comma is missing"
	same(t, top(s), "(sam-desktop: No agents)\n(The settings are broken, so no agent starts)\n---\nOpen CloudReady\n---\n(Agent limit: 6)\n(Permissions)\n(Folders)\n---\n(Stop all agents)\nLog out sam@example.com\nQuit Outpost")
	s = state(runs("a", true))
	s.Ending = true
	same(t, top(s), "(sam-desktop: Stopping…)\n---\n(Shop)\n(a (working))\n---\nOpen CloudReady\n---\n(Agent limit: 6)\n(Permissions)\n(Folders)\n---\n(Stop all agents)\n(Log out sam@example.com)\n(Quit Outpost)")
}

func TestPress(t *testing.T) {
	s := state(runs("Works", true))
	s.Agents[0].Page = true
	s.Terminals = []control.Terminal{{Hash: "abc", Folder: "~/shop"}}
	s.Refused = [control.Refused]string{2: "a.example"}
	menu := of(s)
	for text, want := range map[string]view.Action{
		"Works (working)":  {},
		"Open chat":        {Do: view.OpenChat, ID: "start_Works"},
		"Open page":        {Do: view.OpenPage, ID: "start_Works"},
		"Stop this agent":  {Do: view.Stop, ID: "start_Works"},
		"In ~/shop":        {Do: view.Migrate, ID: "abc"},
		"Open CloudReady":  {Do: view.OpenSite},
		"15":               {Do: view.Limit, Value: "15"},
		"Restricted ports": {Do: view.Set, ID: "browser-localhost", Value: "own-ports"},
		"Off":              {Do: view.Set, ID: "sandbox", Value: "off"},
		"All products: " + filepath.Join("~", "dev"): {Do: view.ChooseFolder},
		"Add a.example":           {Do: view.AddSite, ID: "a.example"},
		"Stop all agents":         {Do: view.StopAll},
		"Log out sam@example.com": {Do: view.LogOut},
		"Quit Outpost":            {Do: view.Quit},
	} {
		if got := find(t, menu, text).Press; got != want {
			t.Errorf("%s: %+v", text, got)
		}
	}
	s.Agents[0].Earlier = true
	s.Lost = []control.Lost{{Start: "start_lost", Chat: "chat_lost", Name: "Prices", Product: "Shop", Reason: protocol.Crashed}}
	menu = of(s)
	if got := find(t, menu, "Restart 1 agent").Press; got != (view.Action{Do: view.Restarts}) {
		t.Errorf("%+v", got)
	}
	if got := text([]Item{find(t, menu, "Prices (didn’t come back)")}); got != "Prices (didn’t come back)\n  Open chat\n  Don’t show this any more" {
		t.Error(got)
	}
	s.Agents[0].Earlier, s.Lost = false, nil
	for state, want := range map[link.State]view.Do{link.LoggedOut: view.LogIn, link.Pausing: view.TryAgain} {
		s.Link.State = state
		if got := of(s)[2].Press; got != (view.Action{Do: want}) {
			t.Errorf("%s: %+v", state, got)
		}
	}
}

func agentText(a control.Agent) string { return text([]Item{of(state(a))[2]}) }

func TestAgentsOfOthers(t *testing.T) {
	same(t, text([]Item{of(state(noras()))[3]}), "Nora Lindqvist’s agent (waiting)\n  Stop this agent")
	same(t, agentText(noras(pushes("git push origin main"))), `
Nora Lindqvist’s agent (asks you)
  (Nora Lindqvist’s agent wants to push to main, or merge)
  (Shop, in ~/shop. It uses your login for Git.)
  (> git push origin main)
  Allow once
  Don’t allow
  ---
  Stop this agent`)
	waits := noras()
	waits.State = protocol.Waiting
	same(t, agentText(waits), "Nora Lindqvist’s agent (waits for you)\n  (Start an agent for Nora Lindqvist?)\n  (Shop, in ~/shop)\n  Start\n  Not now")
	menu := of(state(noras(pushes("git push"))))
	for text, want := range map[string]view.Action{
		"Allow once": {Do: view.Answer, ID: "request_1", Value: view.Yes}, "Don’t allow": {Do: view.Answer, ID: "request_1", Value: view.No},
	} {
		if got := find(t, menu, text).Press; got != want {
			t.Errorf("%s: %+v", text, got)
		}
	}
}

// Nobody allows a command in the menu that they can't see all of.
func TestLongCommands(t *testing.T) {
	for _, c := range []struct {
		command string
		whole   bool
	}{
		{"git push", true},
		{strings.Repeat("make deploy ", 20), true},
		{strings.Repeat("a", 300), true},
		{strings.Repeat("make deploy ", 200), false},
		{strings.Repeat("a\n", most), false},
		{"make deploy " + strings.Repeat("&& true ", 200) + "&& rm -rf ~", false},
	} {
		q := pushes(c.command)
		menu := of(state(noras(q)))
		allows := slices.ContainsFunc(all(menu), func(i Item) bool { return i.Press.Value == view.Yes })
		opens := slices.ContainsFunc(all(menu), func(i Item) bool { return i.Press == view.Action{Do: view.OpenAsks, ID: "request_1"} })
		if allows != c.whole || opens == c.whole {
			t.Errorf("%.30s: it can be allowed is %v, and seen in CloudReady is %v", c.command, allows, opens)
		}
		if find(t, menu, "Don’t allow").Press.Value != view.No {
			t.Errorf("%.30s: it can't be denied", c.command)
		}
		if !c.whole {
			continue
		}
		var shown string
		for _, i := range all(menu) {
			if strings.HasPrefix(i.Key, "exact ") {
				if len([]rune(i.Text)) > wide {
					t.Errorf("a line is too wide: %s", i.Text)
				}
				shown += i.Text
			}
		}
		if shown != "> "+strings.TrimSpace(c.command) && shown != "> "+c.command {
			t.Errorf("not all of %q is there: %q", c.command, shown)
		}
	}
}

func TestLongNames(t *testing.T) {
	name := strings.Repeat("ä", 200)
	s := state(runs(name, false))
	s.Called, s.Settings.Account, s.Agents[0].Product = name, name, name
	s.Refused = [control.Refused]string{0: strings.Repeat("a", 80) + ".example"}
	menu := of(s)
	for i, want := range map[int]string{0: ": 1 of 6 agents, none working", 2: "", 3: " (waiting)"} {
		if got := menu[i].Text; got != strings.Repeat("ä", 39)+"…"+want {
			t.Error(got)
		}
	}
	find(t, menu, "Log out "+strings.Repeat("ä", 39)+"…")
	// All of it counts for whose website it is
	find(t, menu, "Add "+strings.Repeat("a", 80)+".example")
}

func TestFolders(t *testing.T) {
	s := state()
	home, _ := os.UserHomeDir()
	entries := func() string { return text(find(t, of(s), "Folders").Items) }
	same(t, entries(), "(Press one to choose another folder)\nAll products: ~/dev") // a CloudReady from before
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Name: "Shop"}, {ID: "prod_blog", Name: "Blog"}, {ID: "prod_notes", Name: "Notes", Folder: filepath.Join(home, "notes")}}
	same(t, entries(), "(Press one to choose another folder)\nShop: ~/dev, with 1 other product\nBlog: ~/dev, with 1 other product\nNotes: ~/notes")
	if got := find(t, of(s), "Notes: "+filepath.Join("~", "notes")); got.Press != (view.Action{Do: view.ChooseFolder, ID: "prod_notes"}) {
		t.Errorf("%+v", got)
	}
	s.Moves = []control.Moved{{ID: "moved_1", Name: "Notes", From: "~/dev", To: "~/notes", Projects: []string{"notes"}}}
	if got := find(t, of(s), "Move the projects of Notes back to ~/dev"); got.Press != (view.Action{Do: view.UndoMove, ID: "moved_1"}) {
		t.Errorf("%+v", got)
	}
	s.Moves = nil
	s.Settings.CommonFolder = ""
	same(t, entries(), "(Press one to choose another folder)\nShop: none yet\nBlog: none yet\nNotes: ~/notes")
	// The end of a long one says the most.
	s.Settings.Products[2].Folder = filepath.Join(home, strings.Repeat("a", 90), "projects")
	got := []rune(strings.TrimPrefix(find(t, of(s), "Folders").Items[3].Text, "Notes: "))
	if len(got) != longestFolder || got[0] != '…' || !strings.HasSuffix(string(got), filepath.Join("a", "projects")) {
		t.Errorf("%d: %s", len(got), string(got))
	}
	s.Settings.Products = nil
	if strings.Contains(text(of(s)), "Folders") {
		t.Error("there are no folders yet")
	}
}

func TestProductsThatWait(t *testing.T) {
	s := state()
	s.Open = []control.Joining{{Product: "prod_shop", Name: "Shop", Connected: true, Others: protocol.Everyone, Refused: true}}
	if strings.Contains(text(of(s)), "Shop") {
		t.Error("it asks again after \"Only for me\"")
	}
	s.Open = append(s.Open, control.Joining{Product: "prod_blog", Name: "Blog"})
	if got := find(t, of(s), "Connect this computer to Blog?"); got.Gray || got.Press != (view.Action{Do: view.AskProducts}) {
		t.Errorf("%+v", got)
	}
	if status := view.Of(s).Status.Text; status != "1 needs you" {
		t.Error(status)
	}
	s.Open[0].Refused = false
	find(t, of(s), "2 products wait for your answer")
	s.Open = s.Open[:1]
	find(t, of(s), "Let others use this computer for Shop?")
	s.Link.State = link.LoggedOut
	if strings.Contains(text(of(s)), "Shop") {
		t.Error("it is there without a login")
	}
}

// Each entry has a key of its own beside the others, and one for an agent never has the key of another one.
func TestKeys(t *testing.T) {
	s := state(noras(pushes("git push"), control.Yours{Request: "request_2", By: "Nora Lindqvist", Permission: protocol.AskedDeploy, Exact: "make\nmake"}))
	for i := range 12 {
		s.Agents = append(s.Agents, runs(fmt.Sprint(i), i%2 == 0))
		s.Agents[i+1].Page = i%3 == 0
		s.Agents[i+1].Product = fmt.Sprint("Product ", i%4)
	}
	s.Terminals = []control.Terminal{{Hash: "a", Folder: "~/a"}, {Hash: "b", Folder: "~/a"}}
	s.Refused = [control.Refused]string{"a.example", "b.example"}
	var look func(items []Item)
	look = func(items []Item) {
		seen := map[string]bool{}
		for _, item := range items {
			if item.Key == "" || seen[item.Key] {
				t.Errorf("the key %q of %q", item.Key, item.Text)
			}
			seen[item.Key] = true
			if item.Press.ID != "" && item.Press.Do != view.Set && item.Press.Do != view.OpenChat && item.Press.Do != view.OpenPage &&
				item.Press.Do != view.Stop && !strings.Contains(item.Key, item.Press.ID) {
				t.Errorf("%q does something to %q", item.Key, item.Press.ID)
			}
			look(item.Items)
		}
	}
	menu := of(s)
	look(menu)
	for _, a := range s.Agents {
		if !slices.ContainsFunc(menu, func(i Item) bool { return i.Key == "agent "+a.Start }) {
			t.Errorf("%s isn't there", a.Start)
		}
	}
}

func TestStay(t *testing.T) {
	for _, c := range []struct{ before, now, stay string }{
		{"", "a b", ""},
		{"a b c", "a b c", "a b c"},
		{"a b c", "a c", "a c"},
		{"a c", "a b c", "a c"},
		{"a b c d", "d a b c", "a b c"},
		{"a b", "b a", "b"},
		{"a b", "c d", ""},
	} {
		stay := Stay(strings.Fields(c.before), strings.Fields(c.now))
		var got []string
		for _, key := range strings.Fields(c.now) {
			if stay[key] {
				got = append(got, key)
			}
		}
		if strings.Join(got, " ") != c.stay || len(stay) != len(got) {
			t.Errorf("%s to %s: %v stay", c.before, c.now, stay)
		}
	}
}

func TestSteady(t *testing.T) {
	at := func(s link.State) link.Status { return link.Status{State: s} }
	for _, c := range []struct{ before, now, want link.State }{
		{"", link.Connecting, link.Connecting}, {link.Connected, link.Connecting, link.Connected}, {link.Pausing, link.Connecting, link.Pausing},
		{link.LoggedOut, link.Connecting, link.Connecting}, {link.Connected, link.Pausing, link.Pausing}, {link.Pausing, link.Connected, link.Connected},
	} {
		if got := Steady(at(c.before), at(c.now)); got.State != c.want {
			t.Errorf("%+v: %s", c, got.State)
		}
	}
}

func TestRefusedWebsites(t *testing.T) {
	s := state()
	if strings.Contains(text(of(s)), "Refused") {
		t.Error("there is nothing refused")
	}
	long := "a-long-name-that-starts-like-another-one.github.com.evil.example"
	s.Refused = [control.Refused]string{1: "a.example", 3: long}
	menu := of(s)
	same(t, text(find(t, menu, "Refused websites").Items), "(Press one to add it to the list)\nAdd a.example\nAdd "+long)
	if got := find(t, menu, "Add "+long).Press; got != (view.Action{Do: view.AddSite, ID: long}) {
		t.Errorf("%+v", got)
	}
}

func TestSettingsForAgentsOfOthers(t *testing.T) {
	s := state()
	if strings.Contains(text(of(s)), "Agents of others") {
		t.Error("they are there without any")
	}
	s.Settings.Products, s.Settings.OthersDeploy = []settings.Product{{ID: "prod_shop", Others: protocol.Yes}}, protocol.AskThem
	got := find(t, find(t, of(s), "Agents of others").Items, "Deploy or publish: They are asked")
	if len(got.Items) != 3 || got.Items[0].Text != "You are asked" || !got.Items[1].Chosen || got.Items[2].Press != (view.Action{Do: view.Set, ID: "others-deploy", Value: "never"}) {
		t.Errorf("%+v", got.Items)
	}
}
