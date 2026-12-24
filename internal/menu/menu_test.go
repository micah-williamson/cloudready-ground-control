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
)

func state(agents ...control.Agent) control.State {
	return control.State{Link: link.Status{State: link.Connected}, Settings: known(), Sandbox: protocol.SandboxOn, Agents: agents}
}

func known() settings.Settings {
	s := settings.Defaults()
	s.Account = "sam@example.com"
	home, _ := os.UserHomeDir()
	s.CommonFolder = filepath.Join(home, "dev")
	s.Logins = []string{filepath.Join(home, ".aws")}
	return s
}

func runs(name string, working bool) control.Agent {
	return control.Agent{Start: "start_" + name, Chat: "chat_" + name, Name: name, Product: "Shop", State: protocol.Running, Working: working}
}

// text writes the menu as someone sees it: gray entries in parentheses, a check mark as *, and what is in a submenu further in.
func text(items []Item) string {
	var lines []string
	for _, item := range items {
		line := item.Text
		switch {
		case item.Hidden:
			continue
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
	want = strings.ReplaceAll(strings.TrimSpace(want), "~/dev", filepath.Join("~", "dev"))
	if got != want {
		t.Errorf("got\n%s\n\nwant\n%s", got, want)
	}
}

// find gives the entry with this text, also in a submenu.
func find(t *testing.T, items []Item, text string) Item {
	t.Helper()
	for _, item := range all(items) {
		if item.Text == text && !item.Hidden {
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
	same(t, text(Of(state(runs("Agent interactions", true), runs("Outpost", true), runs("Artifacts", false)))), `
(3 agents, 2 working)
Agent interactions (working)
Outpost (working)
Artifacts (listening)
---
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
  Deploy: Ask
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
  (Changes count for agents that start from now on)
Folders
  (Press one to choose another folder)
  All products: ~/dev
Stop all agents
Log out sam@example.com
Quit Outpost`)
}

// top leaves out the submenu.
func top(s control.State) string {
	items := Of(s)
	for i := range items {
		items[i].Items = nil
	}
	return text(items)
}

func TestWhatIsGoingOn(t *testing.T) {
	waits := control.Agent{Start: "start_1", Chat: "chat_1", Product: "Shop", State: protocol.Waiting}
	starts := control.Agent{Start: "start_2", Chat: "chat_2", Product: "Shop", State: protocol.Starting}
	asks := runs("Deploy it", true)
	asks.Asks = 1
	s := state(waits, starts, asks)
	same(t, top(s), "(2 agents, 1 working)\nNew chat in Shop (waits for you)\nNew chat in Shop (starting)\nDeploy it (asks you)\n---\nPermissions\nFolders\nStop all agents\nLog out sam@example.com\nQuit Outpost")
	same(t, top(state(runs("a", false))), "(1 agent, none working)\na (listening)\n---\nPermissions\nFolders\nStop all agents\nLog out sam@example.com\nQuit Outpost")
	same(t, top(state()), "(No agents)\n---\nPermissions\nFolders\n(Stop all agents)\nLog out sam@example.com\nQuit Outpost")

	for at, line := range map[link.State]string{
		link.Pausing: "Not connected, trying again", link.Connecting: "Connecting", link.TooOld: "Not connected: there is a newer version",
	} {
		s := state()
		s.Link.State = at
		same(t, top(s), "(No agents)\n("+line+")\n---\nPermissions\nFolders\n(Stop all agents)\nLog out sam@example.com\nQuit Outpost")
	}
	s = state()
	s.Link.State = link.LoggedOut
	same(t, top(s), "(Not logged in)\nLog in\n---\nPermissions\nQuit Outpost")
	s.Notice = "The code is KDRT-4821"
	same(t, top(s), "(Not logged in)\n(The code is KDRT-4821)\nLog in\n---\nPermissions\nQuit Outpost")
	if got := find(t, Of(s), "Log in").Press; got.Do != LogIn {
		t.Errorf("%+v", got)
	}
	s = state()
	s.Broken = "a comma is missing"
	same(t, top(s), "(No agents)\n(The settings are broken, so no agent starts)\n---\n(Permissions)\n(Folders)\n(Stop all agents)\nLog out sam@example.com\nQuit Outpost")
	s = state(runs("a", true))
	s.Ending = true
	same(t, top(s), "(Stopping…)\na (working)\n---\n(Permissions)\n(Folders)\n(Stop all agents)\n(Log out sam@example.com)\n(Quit Outpost)")
}

func TestPress(t *testing.T) {
	s := state(control.Agent{Start: "start_1", Chat: "chat_1", Name: "Waits", State: protocol.Waiting}, runs("Works", true))
	menu := Of(s)
	for text, want := range map[string]Press{
		"Waits (waits for you)":                      {Do: AskAgain, Start: "start_1"},
		"Works (working)":                            {Do: OpenChat, Chat: "chat_Works"},
		"Stop all agents":                            {Do: StopAll},
		"All products: " + filepath.Join("~", "dev"): {Do: ChooseFolder},
		"Quit Outpost":                               {Do: Quit},
		"Log out sam@example.com":                    {Do: LogOut},
		"Restricted ports":                           {Do: Set, Flag: "browser-localhost", Value: "own-ports"},
		"Off":                                        {Do: Set, Flag: "sandbox", Value: "off"},
	} {
		if got := find(t, menu, text).Press; got != want {
			t.Errorf("%s: %+v", text, got)
		}
	}
	// Whatever can be pressed under "Permissions" can be set, and the menu shows it afterwards.
	for _, item := range all(menu) {
		if item.Press.Do != Set || item.Gray {
			continue
		}
		s := state()
		if err := Change(&s.Settings, item.Press); err != nil {
			t.Errorf("%+v: %v", item.Press, err)
		}
		s.Sandbox = s.Settings.Sandbox
		if !slices.ContainsFunc(all(Of(s)), func(now Item) bool { return now.Press == item.Press && now.Chosen }) {
			t.Errorf("%+v isn't chosen", item.Press)
		}
	}
	if Change(&s.Settings, Press{Do: Set, Flag: "server", Value: "x"}) == nil {
		t.Error("something else can be set")
	}
	if got := Address("https://cloudready.dev", "chat_1"); got != "https://cloudready.dev/app/chats/chat_1" {
		t.Error(got)
	}
}

func TestSandboxOff(t *testing.T) {
	for sandbox, line := range map[protocol.Sandbox]string{protocol.SandboxOff: "Sandbox: Off", protocol.SandboxNone: "No sandbox on this system"} {
		s := state()
		s.Sandbox = sandbox
		menu := Of(s)
		if got := find(t, menu, line).Gray; got != (sandbox == protocol.SandboxNone) {
			t.Errorf("%s: gray is %v", line, got)
		}
		for _, off := range []string{"Agent’s internet: Allow", "Browser, localhost: Restricted ports", "Browser, public internet: Ask"} {
			if !find(t, menu, off).Gray {
				t.Errorf("%s: %s can be changed", line, off)
			}
		}
		if find(t, menu, "Deploy: Ask").Gray {
			t.Error("deploying can't be changed")
		}
	}
}

func TestNoLoginForDeploying(t *testing.T) {
	const line = "To open a login for deploying, run: outpost logins"
	for _, c := range []struct {
		deploy  protocol.Permission
		sandbox protocol.Sandbox
		logins  []string
		want    bool
	}{
		{protocol.Never, protocol.SandboxOn, nil, false},
		{protocol.Ask, protocol.SandboxOn, nil, true},
		{protocol.Allow, protocol.SandboxOn, nil, true},
		{protocol.Allow, protocol.SandboxOn, []string{"/home/sam/.aws"}, false},
		{protocol.Allow, protocol.SandboxOff, nil, false},
		{protocol.Allow, protocol.SandboxNone, nil, false},
	} {
		s := state()
		s.Settings.Permissions.Deploy, s.Sandbox = c.deploy, c.sandbox
		s.Settings.Logins = c.logins
		if got := strings.Contains(text(Of(s)), "("+line+")"); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestEarlierSettings(t *testing.T) {
	one, two := runs("a", true), runs("b", true)
	one.Earlier = true
	find(t, Of(state(one, two)), "1 agent that runs keeps its earlier ones")
	two.Earlier = true
	find(t, Of(state(one, two)), "2 agents that run keep their earlier ones")
}

// Entries can only be added at the end, so there always have to be the same ones.
func TestAlwaysTheSameEntries(t *testing.T) {
	var shape func([]Item) string
	shape = func(items []Item) string {
		said := ""
		for _, item := range items {
			said += fmt.Sprint(item.Line, item.Choice, "[", shape(item.Items), "]")
		}
		return said
	}
	want := shape(Of(state()))
	full := state()
	for i := range Chats {
		full.Agents = append(full.Agents, runs(fmt.Sprint(i), true))
		full.Agents[i].Page = i%2 == 0
	}
	full.Refused = [control.Refused]string{2: "a.example"}
	out := state()
	out.Link.State, out.Sandbox, out.Broken, out.Ending = link.LoggedOut, protocol.SandboxNone, "broken", true
	for _, s := range []control.State{full, out} {
		if shape(Of(s)) != want {
			t.Error("the menu has other entries")
		}
	}
	if !strings.HasPrefix(text(Of(full)), "(50 agents, 50 working)\n0 (working)\n   Open page\n1 (working)\n2 (working)\n") {
		t.Error(top(full))
	}
}

func TestLongNames(t *testing.T) {
	name := strings.Repeat("ä", 200)
	if got := Of(state(runs(name, false)))[4].Text; got != strings.Repeat("ä", 39)+"… (listening)" {
		t.Error(got)
	}
}

func TestFolders(t *testing.T) {
	s := state()
	entries := func() string {
		for _, item := range Of(s) {
			if item.Text == "Folders" {
				return text(item.Items)
			}
		}
		return ""
	}
	same(t, entries(), "(Press one to choose another folder)\nAll products: ~/dev") // a CloudReady from before
	if got := find(t, Of(s), "All products: "+filepath.Join("~", "dev")); got.Press != (Press{Do: ChooseFolder}) {
		t.Errorf("%+v", got)
	}
	home, _ := os.UserHomeDir()
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Name: "Shop"}, {ID: "prod_blog", Name: "Blog"}, {ID: "prod_notes", Name: "Notes", Folder: filepath.Join(home, "notes")}}
	same(t, entries(), "(Press one to choose another folder)\nShop: ~/dev, with 1 other product\nBlog: ~/dev, with 1 other product\nNotes: "+filepath.Join("~", "notes"))
	if got := find(t, Of(s), "Notes: "+filepath.Join("~", "notes")); got.Press != (Press{Do: ChooseFolder, Product: "prod_notes"}) {
		t.Errorf("%+v", got)
	}
	// The end of a long one says the most.
	got := []rune(path(filepath.Join(home, strings.Repeat("a", 90), "projects")))
	if len(got) != longestFolder || got[0] != '…' || !strings.HasSuffix(string(got), filepath.Join("a", "projects")) {
		t.Errorf("%d: %s", len(got), string(got))
	}
}

func TestProductsThatWait(t *testing.T) {
	s := state()
	s.Open = []control.Joining{{Product: "prod_shop", Name: "Shop", Connected: true, Others: protocol.Everyone, Refused: true}}
	if line := products(s, false); !line.Hidden {
		t.Errorf("%+v", line)
	}
	s.Open = append(s.Open, control.Joining{Product: "prod_blog", Name: "Blog"})
	if got := find(t, Of(s), "Connect this computer to Blog?"); got.Hidden || got.Press != (Press{Do: AskProducts}) {
		t.Errorf("%+v", got)
	}
	s.Open[0].Refused = false
	find(t, Of(s), "2 products wait for your answer")
	s.Open = s.Open[:1]
	find(t, Of(s), "Let others use this computer for Shop?")
	if !products(s, true).Hidden {
		t.Error("it is there without a login")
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

func TestPageAndRefusedWebsites(t *testing.T) {
	one := runs("Shop", false)
	one.Page = true
	s := state(one, runs("Other", false))
	long := "a-long-name-that-starts-like-another-one.github.com.evil.example"
	s.Refused = [control.Refused]string{1: "a.example", 3: long}
	menu := Of(s)
	if got := find(t, menu, "   Open page").Press; got != (Press{Do: OpenPage, Start: "start_Shop"}) {
		t.Errorf("%+v", got)
	}
	same(t, text(find(t, menu, "Refused websites").Items), "(Press one to add it to the list)\nAdd a.example\nAdd "+long)
	if got := find(t, menu, "Add "+long).Press; got != (Press{Do: AddSite, Site: long}) {
		t.Errorf("%+v", got)
	}
	if strings.Contains(text(Of(state(one))), "Refused") {
		t.Error("there is nothing refused")
	}
}

func TestAgentsOfOthersOnlySayHowTheyAre(t *testing.T) {
	agent := func(state protocol.State, change func(*control.Agent)) control.Agent {
		a := control.Agent{Start: "start_1", By: "Nora Lindqvist", Product: "Shop", State: state}
		if change != nil {
			change(&a)
		}
		return a
	}
	for want, a := range map[string]control.Agent{
		"Nora Lindqvist’s agent (listening)":           agent(protocol.Running, nil),
		"Nora Lindqvist’s agent (starting)":            agent(protocol.Starting, nil),
		"Nora Lindqvist’s agent (working)":             agent(protocol.Running, func(a *control.Agent) { a.Working = true }),
		"Nora Lindqvist’s agent (waits for an answer)": agent(protocol.Running, func(a *control.Agent) { a.Asks = 1 }),
		"Nora Lindqvist’s agent (asks you)":            agent(protocol.Running, func(a *control.Agent) { a.Yours, a.Asks = []control.Yours{{}}, 1 }),
		"Nora Lindqvist’s agent (at the usage limit)":  agent(protocol.Running, func(a *control.Agent) { a.Needs = protocol.UsageLimit }),
	} {
		if got := find(t, Of(state(a)), want); got.Press != map[bool]Press{true: {Do: AskAgain, Start: "start_1"}}[len(a.Yours) > 0] || got.Gray != (len(a.Yours) == 0) {
			t.Errorf("%s does %+v", want, got.Press)
		}
	}
	if got := find(t, Of(state(agent(protocol.Waiting, nil))), "Nora Lindqvist’s agent (waits for you)"); got.Gray || got.Press != (Press{Do: AskAgain, Start: "start_1"}) {
		t.Errorf("%+v", got)
	}
}

func TestChoicesAboutAgentsOfOthers(t *testing.T) {
	s := state()
	if strings.Contains(text(Of(s)), "Agents of others") {
		t.Error("it is there without any")
	}
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Others: protocol.Yes}}
	got := find(t, Of(s), "Agents of others: deploy: You are asked")
	if len(got.Items) != 3 || got.Items[0].Text != "You are asked" || !got.Items[0].Chosen || got.Items[1].Text != "They are asked" || got.Items[2].Text != "Never" {
		t.Errorf("%+v", got.Items)
	}
	if err := Change(&s.Settings, got.Items[1].Press); err != nil || s.Settings.OthersDeploy != protocol.AskThem || s.Settings.OthersPushMain != protocol.AskRunner {
		t.Errorf("%v: %+v", err, s.Settings)
	}
}
