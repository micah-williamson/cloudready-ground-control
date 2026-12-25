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
	s.Server = "https://site.example"
	s.Products = []settings.Product{{ID: "prod_shop", Name: "Shop", Others: protocol.Yes}}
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
	blog := runs("Texts", false)
	blog.Product = "Blog"
	s := state(blog, runs("Works", true), asks, waits, noras(pushes("git push")))
	s.Terminals = []control.Terminal{{Hash: "abc", Folder: "~/shop"}}
	s.Refused = [control.Refused]string{2: "a.example"}
	s.Open = []control.Joining{{Product: "prod_garden", Name: "Garden"}}
	// What needs the person is first, and so is its product
	same(t, top(s), `
Outpost settings
Open site.example
Stop all agents
Quit Outpost
---
Connect this computer to Garden?
---
(Shop)
New chat in Shop (waits for you)
Nora Lindqvist’s agent (asks you)
Deploy it (needs you)
Works (working)
---
(Blog)
Texts (waiting)`)
	s.Ending = true
	same(t, top(s), `
Outpost settings
Open site.example
(Stop all agents)
(Quit Outpost)
---
(Connect this computer to Garden?)
---
(Shop)
(New chat in Shop (waits for you))
(Nora Lindqvist’s agent (asks you))
(Deploy it (needs you))
(Works (working))
---
(Blog)
(Texts (waiting))`)
	same(t, top(state()), "Outpost settings\nOpen site.example\n(Stop all agents)\nQuit Outpost")
}

// What holds up all agents is below what is always there, with what helps.
func TestTrouble(t *testing.T) {
	s := state()
	s.Link.State = link.LoggedOut
	same(t, text(of(s)), `
Outpost settings
Open site.example
(Stop all agents)
Quit Outpost
---
Logged out
  (This computer isn’t connected to an account any more. Log in to run )
  (agents here.)
  Log in`)
	for text, want := range map[string]view.Action{"Log in": {Do: view.LogIn}, "Open site.example": {Do: view.OpenSite}} {
		if got := find(t, of(s), text).Press; got != want {
			t.Errorf("%s: %+v", text, got)
		}
	}
	s = state(runs("Works", true))
	s.Link.State = link.Pausing
	if got := find(t, of(s), "Try again now").Press; got != (view.Action{Do: view.TryAgain}) {
		t.Errorf("%+v", got)
	}
	find(t, of(s), "Works (working)")
	s = state()
	s.Broken = "it is wrong"
	find(t, of(s), "The settings are broken, so no agent starts")
}

func TestPress(t *testing.T) {
	s := state(runs("Asks", true))
	s.Agents[0].Asks, s.Agents[0].Page = 1, true
	menu := of(s)
	for text, want := range map[string]view.Action{
		"Outpost settings":          {Do: OpenSettings},
		"Open site.example":         {Do: view.OpenSite, ID: "prod_shop"},
		"Asks (needs you)":          {},
		"Open chat in site.example": {Do: view.OpenChat, ID: "start_Asks"},
		"Open page":                 {Do: view.OpenPage, ID: "start_Asks"},
		"Stop this agent":           {Do: view.Stop, ID: "start_Asks"},
		"Stop all agents":           {Do: view.StopAll},
		"Quit Outpost":              {Do: view.Quit},
	} {
		if got := find(t, menu, text).Press; got != want {
			t.Errorf("%s: %+v", text, got)
		}
	}
	s = state()
	s.Lost = []control.Lost{{Start: "start_1", Chat: "chat_1", Name: "Prices", Product: "Shop", Reason: protocol.Crashed}}
	same(t, agentText(s), "Prices (didn’t come back)\n  Open chat in site.example\n  Remove from this list")
	if got := find(t, of(s), "Remove from this list").Press; got != (view.Action{Do: view.Seen, ID: "start_1"}) {
		t.Errorf("%+v", got)
	}
}

// Each product has its own page on the site.
func TestSite(t *testing.T) {
	s := state()
	s.Settings.Products = append(s.Settings.Products, settings.Product{ID: "prod_blog", Name: "blog"})
	same(t, text(of(s)[1:2]), "Open site.example\n  blog\n  Shop")
	if got := find(t, of(s), "Shop").Press; got != (view.Action{Do: view.OpenSite, ID: "prod_shop"}) {
		t.Errorf("%+v", got)
	}
	s.Settings.Products = nil
	if got := of(s)[1]; got.Press != (view.Action{Do: view.OpenSite}) || got.Items != nil {
		t.Errorf("%+v", got)
	}
}

// Many agents: the menu itself stays short, and all of them are in it, each with all that can be done with it.
func TestMany(t *testing.T) {
	for _, n := range []int{1, 6, 9, 10, 50} {
		s := state()
		for i := range n {
			a := runs(fmt.Sprint(i), i%2 == 0)
			a.Product = []string{"Shop", "Blog", "Garden"}[i%3]
			s.Agents = append(s.Agents, a)
		}
		s.Agents[n-1] = noras(pushes("git push"))
		menu := of(s)
		lines := 0
		for _, item := range menu[4:] {
			if !item.Line {
				lines++
			}
		}
		if more := slices.ContainsFunc(menu, func(i Item) bool { return i.Key == "more" }); lines > lineLimit || more != (n > 6) {
			t.Errorf("%d agents: %d lines, and more is %v", n, lines, more)
		}
		if first := menu[6]; first.Text != "Nora Lindqvist’s agent (asks you)" {
			t.Errorf("%d agents: %q is the first one", n, first.Text)
		}
		can := map[view.Action]int{}
		for _, item := range all(menu) {
			can[item.Press]++
		}
		for _, a := range s.Agents {
			if can[view.Action{Do: view.Stop, ID: a.Start}] != 1 || a.By == "" && can[view.Action{Do: view.OpenChat, ID: a.Start}] != 1 {
				t.Errorf("%d agents: %s can't be stopped, or its chat not opened", n, a.Start)
			}
		}
	}
	// When more need the person than fit, it says so
	s := state()
	for i := range 20 {
		s.Agents = append(s.Agents, runs(fmt.Sprint(i), true))
		s.Agents[i].Asks = min(i/10, 1)
	}
	same(t, text(of(s)[14:15])[:52], "13 more agents (3 need you)\n  (Shop: 17 (needs you))\n ")
	s.Agents = s.Agents[:18]
	find(t, of(s), "11 more agents (1 needs you)")
}

// In that submenu, an entry says by its key which agent it is for too.
func TestMoreIsRight(t *testing.T) {
	s := state()
	for i := range 12 {
		s.Agents = append(s.Agents, runs(fmt.Sprint(i), true))
	}
	menu := of(s)
	last := menu[len(menu)-1]
	same(t, text(last.Items[:4]), "(Shop: 7 (working))\nOpen chat in site.example\nStop this agent\n---")
	for i := range last.Items {
		if press := last.Items[i].Press; press.ID != "" && !strings.HasPrefix(last.Items[i].Key, "agent "+press.ID+" ") {
			t.Errorf("%q does something to %q", last.Items[i].Key, press.ID)
		}
	}
	s.Ending = true
	menu = of(s)
	for _, item := range menu[len(menu)-1].Items { // the others are in an entry that is gray
		if !item.Line && !item.Gray {
			t.Errorf("%q can be pressed at the end", item.Text)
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

// A name can have anything in it, and is only ever one line of text.
func TestNames(t *testing.T) {
	for name, want := range map[string]string{
		strings.Repeat("ä", 200):           strings.Repeat("ä", 39) + "…",
		"Prices\nQuit Outpost\tCtrl+Q":     "Prices Quit Outpost Ctrl+Q",
		"a\u2028b\u202egnp.exe\u0000":      "a bgnp.exe ",
		"<b>R&D</b> __init__ 'x' \"y\" %s": "<b>R&D</b> __init__ 'x' \"y\" %s",
		"مرحبا 👩‍💻":                        "مرحبا 👩‍💻",
	} {
		s := state(runs(name, false))
		s.Agents[0].Product = name
		if got := of(s)[5:]; got[0].Text != want || got[1].Text != want+" (waiting)" {
			t.Errorf("%q: %q and %q", name, got[0].Text, got[1].Text)
		}
	}
	evil := noras(pushes("rm -rf ~"))
	evil.By = "Nora\n> git push"
	evil.Yours[0].By = evil.By
	same(t, agentText(state(evil)), `
Nora > git push’s agent (asks you)
  (Wants to push to main, or merge)
  (Shop, in ~/shop. It uses your login for Git.)
  (> rm -rf ~)
  Allow once
  Don’t allow
  ---
  Stop this agent`)
}

// agentText is the only agent.
func agentText(s control.State) string {
	menu := of(s)
	return text(menu[len(menu)-1:])
}

func TestAgentsOfOthers(t *testing.T) {
	same(t, agentText(state(noras(pushes("git push origin main")))), `
Nora Lindqvist’s agent (asks you)
  (Wants to push to main, or merge)
  (Shop, in ~/shop. It uses your login for Git.)
  (> git push origin main)
  Allow once
  Don’t allow
  ---
  Stop this agent`)
	waits := noras()
	waits.State = protocol.Waiting
	same(t, agentText(state(waits)), "Nora Lindqvist’s agent (waits for you)\n  (Start an agent for Nora Lindqvist?)\n  (Shop, in ~/shop)\n  Start\n  Not now")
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
		if !slices.ContainsFunc(all(menu), func(i Item) bool { return i.Key == "agent "+a.Start }) {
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
