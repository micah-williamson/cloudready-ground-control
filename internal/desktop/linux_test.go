//go:build linux

package desktop

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/systray"
)

// ownBus starts a session bus only for this test, so that nothing comes up on the desktop of whoever runs it.
func ownBus(t *testing.T) *dbus.Conn {
	t.Helper()
	program, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon isn't installed, and this test needs a bus of its own")
	}
	command := exec.Command(program, "--session", "--nofork", "--print-address", "--address=unix:path="+filepath.Join(t.TempDir(), "bus"))
	out, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Skipf("dbus-daemon doesn't start here: %v", err)
	}
	t.Cleanup(func() { command.Process.Kill(); command.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon doesn't start here: %v", err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("PATH", t.TempDir()) // no zenity, no systemctl and no browser
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func own(t *testing.T, c *dbus.Conn, name, path string, what any) {
	t.Helper()
	if err := c.Export(what, dbus.ObjectPath(path), name); err != nil {
		t.Fatal(err)
	}
	if got, err := c.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || got != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal(got, err)
	}
}

// notifications is the part of a desktop that shows them.
type notifications struct {
	name  string
	can   []string
	mu    sync.Mutex
	shown []string
	open  []uint32
	slow  time.Duration // from when it is on the screen until the program hears its id
}

func (n *notifications) GetServerInformation() (program, maker, version, spec string, err *dbus.Error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.name, "", "", "1.2", nil
}

func (n *notifications) GetCapabilities() ([]string, *dbus.Error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.can), nil
}

func (n *notifications) Notify(_ string, _ uint32, _, title, text string, actions []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	n.mu.Lock()
	slow := n.slow
	defer func() { time.Sleep(slow) }()
	defer n.mu.Unlock()
	n.shown = append(n.shown, fmt.Sprintf("%s|%s|%s", title, text, strings.Join(actions, ",")))
	id := uint32(len(n.shown))
	n.open = append(n.open, id)
	return id, nil
}

func (n *notifications) CloseNotification(id uint32) *dbus.Error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.open = slices.DeleteFunc(n.open, func(one uint32) bool { return one == id })
	return nil
}

func (n *notifications) count() (shown, open int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.shown), len(n.open)
}

const notes, notesPath = "org.freedesktop.Notifications", "/org/freedesktop/Notifications"

func TestNotification(t *testing.T) {
	c := ownBus(t)
	q := ask.Question{Title: "Start an agent for a new chat?", Text: "<b>Shop</b>, in ~/shop", Yes: "Start", No: "Not now"}
	if got, err := (&Desktop{}).Ask(t.Context(), q); got != ask.None || err == nil {
		t.Errorf("without a desktop: %v, %v", got, err)
	}
	n := &notifications{can: []string{"body", "body-markup"}}
	own(t, c, notes, notesPath, n)
	if got, err := (&Desktop{}).Ask(t.Context(), q); got != ask.None || err == nil {
		t.Errorf("without buttons: %v, %v", got, err)
	}
	n.mu.Lock()
	n.can = append(n.can, "actions")
	n.mu.Unlock()

	other, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for i, step := range []struct {
		signal string
		value  any
		want   ask.Answer
	}{{"ActionInvoked", "yes", ask.Yes}, {"ActionInvoked", "no", ask.No}, {"NotificationClosed", uint32(2), ask.None}} {
		answer := make(chan ask.Answer, 1)
		go func() {
			got, err := (&Desktop{}).Ask(t.Context(), q)
			if err != nil {
				t.Error(err)
			}
			answer <- got
		}()
		fake.Eventually(t, "it is shown", func() bool { shown, _ := n.count(); return shown == i+1 })
		// Another program can't answer, and another notification doesn't count.
		other.Emit(notesPath, notes+".ActionInvoked", uint32(i+1), "yes")
		c.Emit(notesPath, notes+".ActionInvoked", uint32(99), "yes")
		select {
		case got := <-answer:
			t.Fatalf("answered by someone else: %v", got)
		case <-time.After(50 * time.Millisecond):
		}
		c.Emit(notesPath, notes+"."+step.signal, uint32(i+1), step.value)
		if got := <-answer; got != step.want {
			t.Errorf("%s %v: %v", step.signal, step.value, got)
		}
	}
	if want := "Start an agent for a new chat?|&lt;b&gt;Shop&lt;/b&gt;, in ~/shop|yes,Start,no,Not now"; n.shown[0] != want {
		t.Error(n.shown[0])
	}

	// One with a third button
	third := q
	third.Other = "Later"
	got := make(chan ask.Answer, 1)
	go func() {
		answer, _ := (&Desktop{}).Ask(t.Context(), third)
		got <- answer
	}()
	fake.Eventually(t, "it is shown", func() bool { shown, _ := n.count(); return shown == 4 })
	c.Emit(notesPath, notes+".ActionInvoked", uint32(4), "other")
	if answer := <-got; answer != ask.Other || !strings.HasSuffix(n.shown[3], "|yes,Start,other,Later,no,Not now") {
		t.Errorf("%v: %s", answer, n.shown[3])
	}

	// It is taken back before the desktop has said which one it is
	n.mu.Lock()
	n.slow = 100 * time.Millisecond
	n.mu.Unlock()
	_, before := n.count()
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() {
		defer close(over)
		if got, err := (&Desktop{}).Ask(ctx, q); got != ask.None || err != nil {
			t.Errorf("%v, %v", got, err)
		}
	}()
	fake.Eventually(t, "it is shown", func() bool { shown, _ := n.count(); return shown == 5 })
	stop()
	<-over
	if _, open := n.count(); open != before {
		t.Error("the question is still there")
	}
}

func TestZenity(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("PATH", folder)
	t.Setenv("DISPLAY", ":99")
	q := ask.Question{Title: "Connect?", Text: "-- <b>Shop</b>", Yes: "Connect", No: "Don’t connect", Other: "Only for me"}
	for then, want := range map[string]ask.Answer{"exit 0": ask.Yes, "exit 1": ask.No, "echo Only for me; exit 1": ask.Other, "echo Something; exit 1": ask.No} {
		script := "#!/bin/sh\necho \"$@\" > '" + folder + "/asked'\n" + then + "\n"
		if err := os.WriteFile(filepath.Join(folder, "zenity"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		if got, err := zenity(t.Context(), q); got != want || err != nil {
			t.Errorf("%s: %v, %v", then, got, err)
		}
		if asked, _ := os.ReadFile(folder + "/asked"); !strings.Contains(string(asked), "--extra-button=Only for me") || !strings.Contains(string(asked), "--no-markup") {
			t.Errorf("%s", asked)
		}
	}
}

// The folder question is that of zenity or kdialog. Where there is neither, the person is told the command instead.
func TestChooseFolder(t *testing.T) {
	c := ownBus(t)
	n := &notifications{can: []string{"body", "body-markup", "actions"}}
	own(t, c, notes, notesPath, n)
	const prompt = "Choose the folder of Shop"
	dialogs, asked := t.TempDir(), filepath.Join(t.TempDir(), "asked")
	t.Setenv("PATH", dialogs)
	// dialog puts a program there that writes down how it was called, and then does what `then` says.
	dialog := func(name, then string) {
		t.Helper()
		script := "#!/bin/sh\necho " + name + " \"$@\" >> '" + asked + "'\n" + then + "\n"
		if err := os.WriteFile(filepath.Join(dialogs, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	choose := func(want, calls string, told bool) {
		t.Helper()
		os.Remove(asked)
		before, _ := n.count()
		got, err := (&Desktop{}).ChooseFolder(t.Context(), prompt, "/home/sam/dev")
		if err != nil || got != want {
			t.Errorf("%q, %v", got, err)
		}
		made, _ := os.ReadFile(asked)
		var programs []string
		for line := range strings.Lines(string(made)) {
			program, _, _ := strings.Cut(line, " ")
			programs = append(programs, program)
			has := "--file-selection --directory --title=" + prompt + " --filename=/home/sam/dev/"
			if program == "kdialog" {
				has = "--getexistingdirectory /home/sam/dev"
			}
			if !strings.Contains(line, has) {
				t.Errorf("called as %s", line)
			}
		}
		if strings.Join(programs, " ") != calls {
			t.Errorf("called %v, not %q", programs, calls)
		}
		if after, _ := n.count(); (after > before) != told {
			t.Errorf("told: %v", after > before)
		}
	}
	const command = prompt + "|Run in a terminal: outpost connect, or: outpost folders|"

	// Without a screen, no dialog is tried.
	dialog("zenity", "echo /home/sam/other")
	choose("", "", true)
	if got := n.shown[0]; got != command {
		t.Error(got)
	}
	t.Setenv("DISPLAY", ":99")
	choose("/home/sam/other", "zenity", false)
	dialog("zenity", "exit 1") // closed, which isn't the same as no dialog
	dialog("kdialog", "echo /home/sam/other")
	choose("", "zenity", false)
	dialog("zenity", "echo 'cannot open display: :99' >&2; exit 1")
	choose("/home/sam/other", "zenity kdialog", false)
	os.Remove(filepath.Join(dialogs, "zenity"))
	choose("/home/sam/other", "kdialog", false)
	os.Remove(filepath.Join(dialogs, "kdialog"))
	choose("", "", true)
}

func TestChooseLimit(t *testing.T) {
	c := ownBus(t)
	n := &notifications{can: []string{"body", "body-markup", "actions"}}
	own(t, c, notes, notesPath, n)
	dialogs, asked := t.TempDir(), filepath.Join(t.TempDir(), "asked")
	t.Setenv("PATH", dialogs)
	dialog := func(name, then string) {
		t.Helper()
		script := "#!/bin/sh\necho " + name + " \"$@\" > '" + asked + "'\n" + then + "\n"
		if err := os.WriteFile(filepath.Join(dialogs, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	choose := func(want int, call string, told bool) {
		t.Helper()
		os.Remove(asked)
		before, _ := n.count()
		got, err := (&Desktop{}).ChooseLimit(t.Context(), 12, []int{1, 12, 50})
		if err != nil || got != want {
			t.Errorf("%d, %v", got, err)
		}
		if made, _ := os.ReadFile(asked); !strings.Contains(string(made), call) || call == "" && len(made) > 0 {
			t.Errorf("called as %s", made)
		}
		if after, _ := n.count(); (after > before) != told {
			t.Errorf("told: %v", after > before)
		}
	}
	dialog("zenity", "echo 20")
	choose(0, "", true) // without a screen
	if got := n.shown[0]; !strings.HasPrefix(got, "Agent limit: 12|") || !strings.Contains(got, "outpost limit 10") {
		t.Error(got)
	}
	t.Setenv("DISPLAY", ":99")
	choose(20, "--min-value=1 --max-value=50 --value=12", false)
	dialog("zenity", "exit 1") // closed
	choose(0, "zenity", false)
	os.Remove(filepath.Join(dialogs, "zenity"))
	dialog("kdialog", "echo 50")
	choose(50, limitText+" 1 12 50", false)
}

// watcher is the part of a desktop that shows icons.
type watcher struct{ icons chan string }

func (w *watcher) RegisterStatusNotifierItem(path string, sender dbus.Sender) *dbus.Error {
	w.icons <- string(sender) + " " + path
	return nil
}

type properties struct{}

func (properties) Get(_, _ string) (dbus.Variant, *dbus.Error) { return dbus.MakeVariant(true), nil }

// layout is what a desktop gets when it asks for the menu.
type layout struct {
	ID       int32
	What     map[string]dbus.Variant
	Children []dbus.Variant
}

var trayWasThere bool

// The icon with its menu, as a desktop sees them. There is only one icon in a program, so this is one test.
func TestTray(t *testing.T) {
	if trayWasThere {
		t.Skip("a program can show its icon only once, and this one did")
	}
	trayWasThere = true
	c := ownBus(t)
	if (&Desktop{}).Missing() == "" {
		t.Error("there is an icon without a tray")
	}
	own(t, c, "org.gnome.Shell", "/org/gnome/Shell", properties{})
	if why := (&Desktop{}).Missing(); !strings.Contains(why, "AppIndicator") {
		t.Errorf("on GNOME it says %q", why)
	}
	server := fake.NewServer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	store := settings.Store{Folder: filepath.Join(home, "settings")}
	os.Mkdir(filepath.Join(home, "shop"), 0o700)
	if _, err := store.Change(func(s *settings.Settings) error {
		s.Server, s.Account, s.Runner = server.URL, "sam@example.com", fake.Runs.ID
		s.Products = []settings.Product{{ID: fake.Product.ID, Name: fake.Product.Name, Folder: filepath.Join(home, "shop"), Others: protocol.Yes}}
		s.Permissions.NewChat = protocol.Ask
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	credential := protocol.NewCredential()
	server.Know(credential)
	if err := store.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	runner := &fake.Runner{}
	g, err := control.New(control.Config{Version: "0.1.0", Computer: "desk", System: protocol.Linux, Store: store, Journal: journal.Open(store.Log()),
		Runner: runner, Desktop: fake.NewPerson(), Times: fake.Quick})
	if err != nil {
		t.Fatal(err)
	}
	ctx, quit := context.WithCancel(t.Context())
	over, gone := make(chan struct{}), make(chan struct{})
	go func() { defer close(over); g.Run(ctx) }()
	go func() { defer close(gone); (&Desktop{}).Show(over, g, quit) }()
	server.Connected(1)

	// The tray comes after Outpost, as it can at a login.
	time.Sleep(200 * time.Millisecond)
	w := &watcher{icons: make(chan string, 10)}
	const name = "org.kde.StatusNotifierWatcher"
	if err := c.Export(properties{}, "/StatusNotifierWatcher", "org.freedesktop.DBus.Properties"); err != nil {
		t.Fatal(err)
	}
	own(t, c, name, "/StatusNotifierWatcher", w)
	var icon string
	select {
	case icon = <-w.icons:
	case <-time.After(10 * time.Second):
		t.Fatal("the icon never came")
	}
	if why := (&Desktop{}).Missing(); why != "" {
		t.Error(why)
	}
	sender, path, _ := strings.Cut(icon, " ")
	menu := c.Object(sender, dbus.ObjectPath(path+"/Menu"))
	const about = "com.canonical.dbusmenu"
	// anew counts how often the desktop is told that there are other entries. GNOME closes an open submenu then. below has the entries that KDE should ask for
	var anew, below atomic.Int32
	signals := make(chan *dbus.Signal, 1000)
	if err := c.AddMatchSignal(dbus.WithMatchInterface(about), dbus.WithMatchMember("LayoutUpdated")); err != nil {
		t.Fatal(err)
	}
	c.Signal(signals)
	defer c.RemoveSignal(signals)
	go func() {
		for signal := range signals {
			if signal.Name != about+".LayoutUpdated" {
				continue
			}
			if parent := signal.Body[1].(int32); parent == 0 {
				anew.Add(1)
			} else {
				below.Store(parent)
			}
		}
	}()

	// read gives what can be seen, such as "Prices (waits for you) > Start", and the number of each.
	read := func() map[string]int32 {
		found := map[string]int32{}
		var into func(above string, l layout)
		into = func(above string, l layout) {
			for _, child := range l.Children {
				var one layout
				if err := dbus.Store([]any{child.Value()}, &one); err != nil {
					t.Fatal(err)
				}
				if shown, ok := one.What["visible"]; ok && shown.Value() == false {
					continue
				}
				text, _ := one.What["label"].Value().(string)
				found[above+text] = one.ID
				into(above+text+" > ", one)
			}
		}
		var version uint32
		var all layout
		if err := menu.Call(about+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&version, &all); err != nil {
			t.Fatal(err)
		}
		into("", all)
		return found
	}
	see := func(text string) int32 {
		t.Helper()
		var id int32
		fake.Eventually(t, text, func() bool { now, ok := read()[text]; id = now; return ok })
		return id
	}
	press := func(text string) {
		t.Helper()
		if err := menu.Call(about+".Event", 0, see(text), "clicked", dbus.MakeVariant(0), uint32(0)).Err; err != nil {
			t.Fatal(err)
		}
	}
	// open is what the desktop says when the menu comes up and goes away.
	open := func(what string) {
		t.Helper()
		if err := menu.Call(about+".Event", 0, int32(0), what, dbus.MakeVariant(0), uint32(0)).Err; err != nil {
			t.Fatal(err)
		}
	}
	order := func() []string {
		var version uint32
		var all layout
		if err := menu.Call(about+".GetLayout", 0, int32(0), int32(1), []string{}).Store(&version, &all); err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, child := range all.Children {
			var one layout
			dbus.Store([]any{child.Value()}, &one)
			text, line := one.What["label"].Value().(string)
			if !line {
				text = "---"
			}
			texts = append(texts, text)
		}
		return texts
	}
	agent := func(n int, name string) protocol.Start {
		return protocol.Start{Start: fmt.Sprint("start_", n), Chat: fmt.Sprint("chat_", n), Name: name, Product: fake.Product, Key: fake.Key, Lasts: 600_000}
	}

	see("Stop all agents")
	top := []string{"Outpost settings", "Open " + strings.TrimPrefix(server.URL, "http://"), "Stop all agents", "Quit Outpost"}
	if now := order(); !slices.Equal(now, top) {
		t.Errorf("%q", now)
	}
	// has says what is below that
	has := func(agents ...string) bool {
		want := top
		if len(agents) > 0 {
			want = append(append(slices.Clone(top), "---", fake.Product.Name), agents...)
		}
		return slices.Equal(order(), want)
	}
	press("Outpost settings") // there is no window here, and it goes on
	server.Send(agent(1, "a_b"))
	press("a__b (waits for you) > Start") // a single _ would mark a key
	ran := 1
	runner.Agent(t, ran)
	fake.Eventually(t, "it runs", func() bool { return has("a__b (waiting)") })
	fake.Eventually(t, "a desktop that asks for one level hears what else there is", func() bool { return below.Load() == see("a__b (waiting)") })

	// While the menu is open, nothing moves: what comes is there afterwards, and what goes still has its place
	server.Send(agent(2, "Prices"))
	server.Send(agent(3, "Texts"))
	prices, texts := see("Prices (waits for you) > Start"), see("Texts (waits for you) > Start")
	open("opened")
	time.Sleep(50 * time.Millisecond)
	if systray.SaysClosed() {
		t.Error("nobody said that it closed")
	}
	before := order()
	server.Send(agent(4, "Blog"))
	fake.Eventually(t, "it waits", func() bool { return server.States("start_4") == "waiting" })
	server.Send(protocol.Stop{Start: "start_2"})
	fake.Eventually(t, "it stopped", func() bool { return server.States("start_2") == "waiting stopped" })
	if now := order(); !slices.Equal(now, before) {
		t.Errorf("the open menu has others: %q", now)
	}
	// What was shown for the one that is gone does nothing to another one, also when it is pressed now
	menu.Call(about+".Event", 0, prices, "clicked", dbus.MakeVariant(0), uint32(0))
	open("closed")
	if !systray.SaysClosed() {
		t.Error("it doesn't know that it closed")
	}
	see("Blog (waits for you) > Start")
	if see("Texts (waits for you) > Start") != texts {
		t.Error("an entry that stays became another one")
	}
	if !has("Texts (waits for you)", "Blog (waits for you)", "a__b (waiting)") {
		t.Errorf("%q", order())
	}
	menu.Call(about+".Event", 0, prices, "clicked", dbus.MakeVariant(0), uint32(0)) // it is gone
	time.Sleep(50 * time.Millisecond)
	if got := []string{server.States("start_3"), server.States("start_4")}; !slices.Equal(got, []string{"waiting", "waiting"}) {
		t.Errorf("others were answered: %q", got)
	}
	press("Blog (waits for you) > Not now")
	fake.Eventually(t, "only that one", func() bool { return server.States("start_4") != "waiting" && server.States("start_3") == "waiting" })
	see("Texts (waits for you)")

	// The same for agents that run: what comes and goes meanwhile changes nothing about who is stopped, or whose question is answered
	run := func(start protocol.Start, name string) *fake.Agent {
		t.Helper()
		server.Send(start)
		press(name + " (waits for you) > Start")
		ran++
		return runner.Agent(t, ran)
	}
	asks := func(n int, command string) <-chan bool {
		start := agent(n, "")
		start.Chat, start.By = fmt.Sprint("other_", n), fake.Nora
		job, said := run(start, fake.Nora.Name+"’s agent"), make(chan bool, 1)
		go func() {
			answer, _ := job.Host.Ask(t.Context(), protocol.AskedPushMain, command, job.Job.Folder)
			said <- answer.Allow
		}()
		see(fake.Nora.Name + "’s agent (asks you) > > " + command)
		return said
	}
	run(agent(10, "Ten"), "Ten")
	eleven := run(agent(11, "Eleven"), "Eleven")
	first := asks(12, "git push one")
	allow := see(fake.Nora.Name + "’s agent (asks you) > Allow once")
	stopTen, stopEleven := see("Ten (waiting) > Stop this agent"), see("Eleven (waiting) > Stop this agent")
	open("opened")
	time.Sleep(50 * time.Millisecond)
	before = order()
	time.Sleep(150 * time.Millisecond) // what was new in it is told by then
	told := anew.Load()
	server.Send(protocol.Stop{Start: "start_10"})
	server.Send(protocol.Stop{Start: "start_12"})
	fake.Eventually(t, "both stopped", func() bool {
		return strings.HasSuffix(server.States("start_10"), " stopped") && strings.HasSuffix(server.States("start_12"), " stopped")
	})
	server.Send(agent(13, "Thirteen"))
	fake.Eventually(t, "it waits", func() bool { return server.States("start_13") == "waiting" })
	who := func(text, other string) bool { // how it is can be new
		text, _, _ = strings.Cut(text, " (")
		other, _, _ = strings.Cut(other, " (")
		return text == other
	}
	if now := order(); !slices.EqualFunc(now, before, who) {
		t.Errorf("the open menu has others: %q", now)
	}
	eleven.Host.Working(true)
	see("Eleven (working) > Stop this agent")
	if now := anew.Load(); now != told {
		t.Errorf("the open submenu closed %d times", now-told)
	}
	menu.Call(about+".Event", 0, stopTen, "clicked", dbus.MakeVariant(0), uint32(0))
	menu.Call(about+".Event", 0, allow, "clicked", dbus.MakeVariant(0), uint32(0))
	if <-first {
		t.Error("an agent that is gone was allowed something")
	}
	press("Thirteen (waits for you) > Start")
	ran++
	runner.Agent(t, ran)
	second := asks(14, "git push two")
	menu.Call(about+".Event", 0, stopTen, "clicked", dbus.MakeVariant(0), uint32(0))
	menu.Call(about+".Event", 0, allow, "clicked", dbus.MakeVariant(0), uint32(0))
	time.Sleep(100 * time.Millisecond)
	select {
	case <-second:
		t.Error("the answer to one question was one to another")
	default:
	}
	menu.Call(about+".Event", 0, stopEleven, "clicked", dbus.MakeVariant(0), uint32(0))
	fake.Eventually(t, "that one stopped", func() bool { return strings.HasSuffix(server.States("start_11"), " stopped") })
	press(fake.Nora.Name + "’s agent (asks you) > Allow once")
	if !<-second {
		t.Error("it wasn't allowed")
	}
	for _, n := range []string{"1", "13", "14"} {
		if got := server.States("start_" + n); strings.Contains(got, "stopped") {
			t.Errorf("start_%s: %s", n, got)
		}
	}
	for _, n := range []int{13, 14} {
		server.Send(protocol.Stop{Start: fmt.Sprint("start_", n)})
	}

	// Cinnamon only says that the menu is about to come up, and never that it went away
	cinnamon := func() {
		t.Helper()
		if err := menu.Call(about+".AboutToShowGroup", 0, []int32{0}).Err; err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	fake.Eventually(t, "the menu has moved", func() bool { return has("Texts (waits for you)", "a__b (waiting)") })
	for range 2 { // also when it comes up once more
		cinnamon()
		before = order()
		server.Send(agent(5, "Pages"))
		fake.Eventually(t, "it waits", func() bool { return server.States("start_5") == "waiting" })
		if now := order(); !slices.Equal(now, before) {
			t.Errorf("the open menu has others: %q", now)
		}
	}
	press("Texts (waits for you) > Start") // a click closes it
	see("Pages (waits for you)")
	runner.Agent(t, ran+1)
	press("Stop all agents")
	fake.Eventually(t, "nobody is there", func() bool { return has() })
	if got := server.States("start_3"); !strings.HasSuffix(got, "stopped") {
		t.Error(got)
	}
	changed := make(chan struct{})
	go func() { // with -race this finds an icon that changes while it is sent
		defer close(changed)
		for n := range 30 {
			systray.SetIcon(look{agents: n}.png(64))
		}
	}()
	for range 100 {
		if err := c.Object(sender, dbus.ObjectPath(path)).Call("org.freedesktop.DBus.Properties.GetAll", 0, "org.kde.StatusNotifierItem").Err; err != nil {
			t.Fatal(err)
		}
	}
	<-changed
	press("Quit Outpost")
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("it didn't quit")
	}
}

func TestDesktopOf(t *testing.T) {
	got := desktopOf("HOME=/x\nDISPLAY=:0\nXAUTHORITY=/run/a=b\nSECRET=1\n", []string{"HOME=/y"})
	if want := []string{"HOME=/y", "DISPLAY=:0", "XAUTHORITY=/run/a=b"}; !slices.Equal(got, want) {
		t.Error(got)
	}
	if got := desktopOf("HOME=/x\nDISPLAY=\n", nil); got != nil {
		t.Error(got)
	}
}

// gnomes takes all notifications of a program away when the connection of its first one is gone, as GNOME does.
type gnomes struct {
	notifications
	from []string
}

func (g *gnomes) Notify(sender dbus.Sender, _ string, _ uint32, _, title, text string, actions []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	g.mu.Lock()
	g.from = append(g.from, string(sender))
	g.mu.Unlock()
	return g.notifications.Notify("", 0, "", title, text, actions, nil, 0)
}

func TestTheWindowOpensFromANotification(t *testing.T) {
	c := ownBus(t)
	g := &gnomes{notifications: notifications{can: []string{"body", "actions"}}}
	own(t, c, notes, notesPath, g)
	push := ask.Question{Title: "Allow Nora’s agent to push?", Text: "> git push", Yes: "Allow", No: "Don’t allow", Exact: true}
	type came struct {
		answer ask.Answer
		tokens []string
	}
	asks := func(q ask.Question, window bool) chan came {
		shown, _ := g.count()
		got := make(chan came, 1)
		go func() {
			var one came
			opens := func(token string) { one.tokens = append(one.tokens, token) }
			if !window {
				opens = nil
			}
			var err error
			if one.answer, err = question(t.Context(), q, opens); err != nil {
				t.Error(err)
			}
			got <- one
		}()
		fake.Eventually(t, "it is shown", func() bool { now, _ := g.count(); return now == shown+1 })
		return got
	}
	first, second := asks(push, true), asks(push, true)
	// "Allow" isn't there beside a command that can be cut, and doesn't count when it comes all the same
	if want := "Allow Nora’s agent to push?|> git push|open,Open Outpost,no,Don’t allow,default,Open Outpost"; g.shown[0] != want {
		t.Error(g.shown[0])
	}
	c.Emit(notesPath, notes+".ActionInvoked", uint32(1), "yes")
	select {
	case got := <-first:
		t.Fatalf("answered with a button that isn't there: %v", got)
	case <-time.After(50 * time.Millisecond):
	}
	c.Emit(notesPath, notes+".ActionInvoked", uint32(1), "no")
	if got := <-first; got.answer != ask.No || got.tokens != nil {
		t.Errorf("%+v", got)
	}
	// The other one is still there, from the same connection
	if g.from[0] != g.from[1] || !slices.Contains(c.Names(), notes) {
		t.Errorf("GNOME would have taken the second one away: %v", g.from)
	}
	var there bool
	if err := c.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, g.from[0]).Store(&there); err != nil || !there {
		t.Errorf("the connection is gone after the first answer: %v", err)
	}
	c.Emit(notesPath, notes+".ActivationToken", uint32(1), "of another one")
	c.Emit(notesPath, notes+".ActivationToken", uint32(2), "token-2")
	c.Emit(notesPath, notes+".ActionInvoked", uint32(2), "default")
	if got := <-second; got.answer != ask.None || !slices.Equal(got.tokens, []string{"token-2"}) {
		t.Errorf("opening the window is no answer: %+v", got)
	}

	// Xfce makes a button of what the others have beside the buttons
	g.mu.Lock()
	g.name = "Xfce Notify Daemon"
	g.mu.Unlock()
	onXfce := asks(push, true)
	c.Emit(notesPath, notes+".ActionInvoked", uint32(3), "open")
	if got := <-onXfce; len(got.tokens) != 1 || !strings.HasSuffix(g.shown[2], "|open,Open Outpost,no,Don’t allow") {
		t.Errorf("%+v: %s", got, g.shown[2])
	}

	// Without a window, all is as it was, but on GNOME. There zenity shows the command
	third := asks(push, false)
	c.Emit(notesPath, notes+".ActionInvoked", uint32(4), "yes")
	if got := <-third; got.answer != ask.Yes || !strings.HasSuffix(g.shown[3], "|yes,Allow,no,Don’t allow") {
		t.Errorf("%+v: %s", got, g.shown[3])
	}
	if _, err := c.RequestName("org.gnome.Shell", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if got, err := question(t.Context(), push, nil); got != ask.None || err == nil {
		t.Errorf("a command in a notification of GNOME: %v, %v", got, err)
	}
	if shown, _ := g.count(); shown != 4 {
		t.Error(g.shown)
	}
}

func TestWhatTheWindowLacks(t *testing.T) {
	for release, want := range map[string]string{
		"ID=ubuntu\nID_LIKE=debian\n": "libwebkit2gtk-4.1-0", "ID=fedora\n": "webkit2gtk4.1", "ID=arch\n": "webkit2gtk-4.1", "ID=homemade\n": "",
	} {
		if got := getWebKit(release); !strings.HasSuffix(got, want) || (want == "") != (got == "") {
			t.Errorf("%q: %q", release, got)
		}
	}
	if p := lacks("libwebkit2gtk-4.1.so.0: cannot open shared object file"); !strings.Contains(p.What, "WebKitGTK 4.1") {
		t.Error(p)
	}
	if p := lacks("exit status 2"); p.What != "" {
		t.Error(p)
	}
}
