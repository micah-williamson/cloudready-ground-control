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

// text writes the menu as someone sees it: gray entries in parentheses, and what is in a submenu further in.
func text(items []Item) string {
	var lines []string
	for _, item := range items {
		line := item.Text
		if item.Line {
			line = "---"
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

// top leaves out the submenus.
func top(s control.State) string {
	items := of(s)
	for i := range items {
		items[i].Items = nil
	}
	return text(items)
}

func TestWhatIsThere(t *testing.T) {
	waits := control.Agent{Start: "start_1", Chat: "chat_1", Product: "Shop", State: protocol.Waiting}
	asks := runs("Deploy it", true)
	asks.Asks = 1
	s := state(runs("Works", true), asks, waits, noras(pushes("git push")))
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Name: "Shop", Others: protocol.Yes}}
	s.Terminals = []control.Terminal{{Hash: "abc", Folder: "~/shop"}}
	s.Refused = [control.Refused]string{2: "a.example"}
	s.Open = []control.Joining{{Product: "prod_blog", Name: "Blog"}}
	// No settings, and no agents that need nothing: those are in the window
	same(t, top(s), `
Open Outpost
---
Connect this computer to Blog?
New chat in Shop (waits for you)
Nora Lindqvist’s agent (asks you)
Deploy it (needs you)
---
Stop all agents
Quit Outpost`)
	s.Ending = true
	same(t, top(s), `
Open Outpost
---
(Connect this computer to Blog?)
(New chat in Shop (waits for you))
(Nora Lindqvist’s agent (asks you))
(Deploy it (needs you))
---
(Stop all agents)
(Quit Outpost)`)
	same(t, top(state(runs("Works", true))), "Open Outpost\n---\nStop all agents\nQuit Outpost")
	same(t, top(state()), "Open Outpost\n---\n(Stop all agents)\nQuit Outpost")
	s = state()
	s.Link.State = link.LoggedOut
	same(t, top(s), "Open Outpost\n---\nQuit Outpost")
}

func TestPress(t *testing.T) {
	s := state(runs("Asks", true))
	s.Agents[0].Asks, s.Agents[0].Page = 1, true
	menu := of(s)
	for text, want := range map[string]view.Action{
		"Open Outpost":     {Do: OpenWindow},
		"Asks (needs you)": {},
		"Open chat":        {Do: view.OpenChat, ID: "start_Asks"},
		"Open page":        {Do: view.OpenPage, ID: "start_Asks"},
		"Stop this agent":  {Do: view.Stop, ID: "start_Asks"},
		"Stop all agents":  {Do: view.StopAll},
		"Quit Outpost":     {Do: view.Quit},
	} {
		if got := find(t, menu, text).Press; got != want {
			t.Errorf("%s: %+v", text, got)
		}
	}
}

// What the icon says when the mouse is on it.
func TestHead(t *testing.T) {
	s := state(runs("a", true), runs("b", false))
	s.Called = strings.Repeat("ä", 200)
	name := strings.Repeat("ä", 39) + "…"
	if got := Head(view.Of(s)); got != name+": 2 of 6 agents, 1 working" {
		t.Error(got)
	}
	s.Link.State = link.LoggedOut
	if got := Head(view.Of(s)); got != name+": Logged out" {
		t.Error(got)
	}
	s.Ending = true
	if got := Head(view.Of(s)); got != name+": Stopping…" {
		t.Error(got)
	}
}

func TestLongNames(t *testing.T) {
	s := state(runs(strings.Repeat("ä", 200), false))
	s.Agents[0].Asks = 1
	if got := of(s)[2].Text; got != strings.Repeat("ä", 39)+"… (needs you)" {
		t.Error(got)
	}
}

func agentText(a control.Agent) string { return text([]Item{of(state(a))[2]}) }

func TestAgentsOfOthers(t *testing.T) {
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
		s.Agents[i+1].Product, s.Agents[i+1].Asks = fmt.Sprint("Product ", i%4), 1
	}
	s.Open = []control.Joining{{Product: "prod_blog", Name: "Blog"}}
	var look func(items []Item)
	look = func(items []Item) {
		seen := map[string]bool{}
		for _, item := range items {
			if item.Key == "" || seen[item.Key] {
				t.Errorf("the key %q of %q", item.Key, item.Text)
			}
			seen[item.Key] = true
			if item.Press.ID != "" && item.Press.Do != view.OpenChat && item.Press.Do != view.OpenPage &&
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
