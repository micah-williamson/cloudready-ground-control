package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/ask"
	"github.com/micah-williamson/cloudready-ground-control/internal/control"
	"github.com/micah-williamson/cloudready-ground-control/internal/fake"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

// service runs Ground Control in the test itself.
type service struct {
	app     App
	over    sync.WaitGroup
	removed bool
}

func (s *service) Install(string) error {
	s.over.Go(func() { s.app.Do(context.Background(), []string{"run"}) })
	return nil
}
func (s *service) Remove() error { s.removed = true; return nil }

// noIcon is a desktop without a tray.
type noIcon struct{}

func (noIcon) Show(over <-chan struct{}, _ *control.Control, _ func()) { <-over }
func (noIcon) Missing() string                                         { return "this is a test" }

type trial struct {
	App
	t       *testing.T
	server  *fake.Server
	person  *fake.Person
	service *service
	out     *bytes.Buffer
	opened  []string // in the browser
}

func set(t *testing.T) *trial {
	home, err := os.MkdirTemp("", "gc") // t.TempDir can be too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	r := &trial{t: t, server: fake.NewServer(t), person: fake.NewPerson(), service: &service{}, out: &bytes.Buffer{}}
	r.App = App{Version: "0.1.0", Out: r.out, Store: settings.Store{Folder: filepath.Join(home, "settings")}, Folder: filepath.Join(home, "shop"),
		Program: "/opt/ground-control", Desktop: r.person, Terminal: noTerminal, Runner: &fake.Runner{}, Service: r.service, Icon: noIcon{}, Times: fake.Quick}
	r.Open = func(address string) error { r.opened = append(r.opened, address); return nil }
	os.Mkdir(r.Folder, 0o700)
	r.service.app = r.App
	r.service.app.Out = io.Discard
	t.Cleanup(func() { r.end(context.Background()); r.service.over.Wait() })
	return r
}

var noTerminal = ask.Terminal{Open: func() (io.ReadWriteCloser, error) { return nil, errors.New("no terminal") }}

func typing(text string) ask.Terminal {
	return ask.Terminal{Open: func() (io.ReadWriteCloser, error) {
		return struct {
			io.Reader
			io.Writer
			io.Closer
		}{strings.NewReader(text), io.Discard, io.NopCloser(nil)}, nil
	}}
}

// do runs a command, and gives what it said.
func (r *trial) do(arguments ...string) (string, error) {
	r.out.Reset()
	err := r.Do(r.t.Context(), arguments)
	return r.out.String(), err
}

func (r *trial) must(arguments ...string) string {
	r.t.Helper()
	said, err := r.do(arguments...)
	if err != nil {
		r.t.Fatalf("%v: %v", arguments, err)
	}
	return said
}

func (r *trial) install(more ...string) (string, error) {
	return r.do(append([]string{"install", "--key", fake.Key, "--server", r.server.URL}, more...)...)
}

func has(t *testing.T, text string, all ...string) {
	t.Helper()
	for _, one := range all {
		if !strings.Contains(text, one) {
			t.Errorf("%q isn't in:\n%s", one, text)
		}
	}
}

func TestFromInstallToUninstall(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	said, err := r.install("--sandbox", "on", "--new-chat", "ask", "--edit", "allow", "--commands", "allow", "--internet", "allow", "--browser-localhost", "own-ports", "--browser-internet", "never",
		"--commit", "allow", "--pull-request", "allow", "--push-main", "never", "--deploy", "ask")
	if err != nil {
		t.Fatal(err)
	}
	sandbox := "isn't a guarantee"
	if noSandbox() {
		sandbox = "Without the sandbox"
	}
	has(t, said, "sam@example.com", "including keys", sandbox, "Connected to CloudReady")
	want := ask.Question{Title: "Connect this computer?", Yes: "Connect", No: "Cancel", Text: "The CloudReady account sam@example.com at " + r.server.URL +
		" can then start agents here, in " + filepath.Join("~", "shop") + ", with the permissions you chose."}
	if got := r.person.Asked()[0]; got != want {
		t.Errorf("asked %+v", got)
	}
	hello := r.server.Connected(1)
	if hello.Permissions.NewChat != protocol.Ask || hello.Permissions.Deploy != protocol.Ask || hello.Permissions.PushMain != protocol.Never {
		t.Errorf("%+v", hello.Permissions)
	}
	if _, err := r.do("run"); err == nil {
		t.Error("it runs twice")
	}
	if _, err := r.install("--push-main", "allow"); err == nil {
		t.Error("a second install changed the settings")
	}

	// Another folder.
	r.server.SetProducts(protocol.ProductThere{ID: fake.Product.ID, Name: "Shop"}, protocol.ProductThere{ID: "prod_blog", Name: "Blog", Wanted: true},
		protocol.ProductThere{ID: "prod_docs", Name: "Docs"})
	r.Folder = filepath.Join(filepath.Dir(r.Folder), "blog")
	os.Mkdir(r.Folder, 0o700)
	has(t, r.must("add"), "Blog works in", "blog")
	if hello := r.server.Connected(2); len(hello.Products) != 2 || hello.Products[1].ID != "prod_blog" {
		t.Errorf("%+v", hello.Products)
	}

	has(t, r.must("permissions", "--deploy", "never"), "from now on")
	has(t, r.must("websites", "--add", "https://docs.example.com/x", "--remove", "gitlab.com"), "Added docs.example.com", "Removed gitlab.com")
	if got := r.must("websites"); !strings.Contains(got, "docs.example.com\n") || strings.Contains(got, "gitlab.com") {
		t.Error(got)
	}
	if hello := r.server.Connected(3); hello.Permissions.Deploy != protocol.Never || hello.Permissions.NewChat != protocol.Ask {
		t.Errorf("%+v", hello.Permissions)
	}

	// A new chat, answered in the terminal.
	r.server.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Name: "Why?", Product: fake.Product, Key: fake.Key, Lasts: 600_000})
	fake.Eventually(t, "it waits", func() bool { return r.server.States("start_1") == "waiting" })
	has(t, r.must("status"), "Connected to CloudReady as sam@example.com", "No icon in the taskbar: this is a test", "Agents: 1", "Why?", "ground-control approve", "Blog: ", "Never", "Its own ports")
	if _, err := r.do("approve"); err == nil || r.server.States("start_1") != "waiting" {
		t.Error("approved without a terminal")
	}
	r.Terminal = typing("start\n")
	r.must("approve")
	fake.Eventually(t, "it runs", func() bool { return r.server.States("start_1") == "waiting starting running" })
	has(t, r.must("approve"), "No chat waits")

	has(t, r.must("stop"), "stopped")
	r.service.over.Wait()
	if got := r.server.States("start_1"); got != "waiting starting running stopped" {
		t.Error(got)
	}
	has(t, r.must("stop"), "isn't running")
	has(t, r.must("status"), "Not running")
	r.must("start")
	r.server.Connected(4)

	has(t, r.must("uninstall"), "/opt/ground-control")
	r.service.over.Wait()
	if r.server.Known() != "" || !r.service.removed {
		t.Error("still known to CloudReady, or still started at login")
	}
	if _, err := os.Stat(r.Store.Folder); err == nil {
		all, _ := os.ReadDir(r.Store.Folder)
		t.Errorf("left: %v", all)
	}
	r.must("uninstall") // there is nothing any more
	has(t, r.must("status"), "Not set up")
	if _, err := os.Stat(r.Store.Folder); err == nil {
		t.Error("a command made the folder again")
	}
}

func TestWhatTheSandboxLacks(t *testing.T) {
	if noSandbox() {
		t.Skip("there is no sandbox here")
	}
	r := set(t)
	r.Problems = func(context.Context) []sandbox.Problem {
		return []sandbox.Problem{{What: "bwrap missing", Fix: "sudo apt install bubblewrap"}}
	}
	r.person.Answers <- ask.Yes
	said, err := r.install()
	if err != nil {
		t.Fatal(err)
	}
	const why = "No agent can start yet"
	has(t, said, why, "bwrap missing", "\nsudo apt install bubblewrap\n")
	has(t, r.must("status"), why)
	if said := r.must("permissions", "--sandbox", "off"); strings.Contains(said, why) {
		t.Errorf("the sandbox is off, and it says:\n%s", said)
	}
	has(t, r.must("permissions", "--sandbox", "on"), why)
	r.Problems = func(context.Context) []sandbox.Problem { return nil }
	if said := r.must("status"); strings.Contains(said, why) {
		t.Errorf("nothing is missing, and it says:\n%s", said)
	}
	r.PageProblems = func() []sandbox.Problem {
		return []sandbox.Problem{{What: "xauth missing", Fix: "sudo apt install xauth"}}
	}
	said = r.must("status")
	if has(t, said, "Agents can't show you pages", "\nsudo apt install xauth\n"); strings.Contains(said, why) {
		t.Errorf("only the window lacks something, and it says:\n%s", said)
	}
}

// Such as a Windows that is too old for the sandbox
func TestAComputerWithoutASandbox(t *testing.T) {
	real := noSandbox
	noSandbox = func() bool { return true }
	t.Cleanup(func() { noSandbox = real })
	r := set(t)
	r.Problems = func(context.Context) []sandbox.Problem {
		return []sandbox.Problem{{What: "This Windows has no sandbox"}}
	}
	r.person.Answers <- ask.Yes
	said, err := r.install("--sandbox", "on")
	if err != nil {
		t.Fatal(err)
	}
	const why = "This Windows has no sandbox. Agents start here without a sandbox."
	has(t, said, why, "Without the sandbox, an agent can open whatever you can")
	has(t, r.must("status"), why, "No sandbox on this system")
}

func TestInstallThatDoesNotGoOn(t *testing.T) {
	r := set(t)
	nothing := func(what string) {
		t.Helper()
		if _, err := os.Stat(r.Store.Folder); err == nil {
			t.Errorf("%s: something was written", what)
		}
		if r.server.Known() != "" {
			t.Errorf("%s: connected", what)
		}
	}
	bad := func(what string, arguments ...string) {
		t.Helper()
		if _, err := r.install(arguments...); err == nil {
			t.Errorf("%s: no error", what)
		}
		nothing(what)
	}
	bad("an unknown value", "--deploy", "sometimes")
	bad("ask for the internet", "--internet", "ask")
	bad("never for new chats", "--new-chat", "never")
	bad("an unknown flag", "--skip-permissions")
	bad("something extra", "now")
	r.Administrator = true
	bad("as root")
	r.Administrator = false
	bad("another key", "--key", strings.Repeat("0", 32))
	bad("a server without https", "--server", "http://example.com")
	if len(r.person.Asked()) != 0 {
		t.Error("asked about something that can't be done")
	}
	r.person.Answers <- ask.No
	bad("cancelled")
	r.person.Answers <- ask.No
	bad("cancelled without a sandbox", "--sandbox", "off")
	if asked := r.person.Asked(); !noSandbox() && !strings.HasSuffix(asked[len(asked)-1].Text, " These agents have no sandbox, so they can open whatever you can.") {
		t.Error("the question doesn't say that there is no sandbox:", asked)
	}
	r.person.Answers <- ask.None
	bad("no answer")
	r.Desktop = ask.Nobody{}
	bad("nobody there")
	r.Terminal = typing("")
	bad("a terminal without an answer")
	r.Terminal = typing("connect\n")
	project := r.Folder
	r.Folder, _ = os.UserHomeDir()
	bad("the home folder")
	r.Folder = project

	// The answer to the terminal counts, and a flag that is missing gets its default.
	if _, err := r.install("--deploy", "ask"); err != nil {
		t.Fatal(err)
	}
	now, err := r.Store.Load()
	want := settings.Defaults().Permissions
	want.Deploy = protocol.Ask
	if err != nil || now.Permissions != want || now.Sandbox != protocol.SandboxOn {
		t.Errorf("%+v, %v", now, err)
	}
}

func TestTheAnswerToTheSetupGetsLost(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	lost := false
	r.server.Refuse(func(q *http.Request) int {
		if q.URL.Path == "/api/ground-control/setup" && !lost {
			lost = true
			return http.StatusBadGateway
		}
		return 0
	})
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
}

func TestLoggedInAgain(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install("--deploy", "ask"); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	r.server.Know("")
	r.server.Drop()
	fake.Eventually(t, "logged out", func() bool { found, _ := r.Store.Credential(); return found == "" })
	has(t, r.must("status"), "Not logged in", "Shop: ")
	if _, err := r.do("add"); err == nil {
		t.Error("added without a login")
	}
	// The same account keeps its folders. The one that runs takes the new login.
	r.Folder = filepath.Join(filepath.Dir(r.Folder), "second")
	os.Mkdir(r.Folder, 0o700)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if hello := r.server.Connected(2); len(hello.Products[0].Folders) != 2 || hello.Permissions.Deploy != protocol.Never {
		t.Errorf("%+v", hello)
	}
	// Another account doesn't get them.
	r.server.Know("")
	r.server.Drop()
	fake.Eventually(t, "logged out", func() bool { found, _ := r.Store.Credential(); return found == "" })
	r.Store.Change(func(s *settings.Settings) error { s.Account = "someone@example.com"; return nil })
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if hello := r.server.Connected(3); len(hello.Products[0].Folders) != 1 {
		t.Errorf("%+v", hello)
	}
}

func TestUninstallWithoutAConnection(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	has(t, r.must("uninstall"), "Disconnect")
	if _, err := os.Stat(r.Store.Folder); err == nil {
		t.Error("the folder is still there")
	}
}

func TestWhichProduct(t *testing.T) {
	one, two, three := protocol.ProductThere{ID: "p1", Name: "Shop"}, protocol.ProductThere{ID: "p2", Name: "Blog"}, protocol.ProductThere{ID: "p3", Name: "Shop"}
	waits := protocol.ProductThere{ID: "p4", Name: "Docs", Wanted: true}
	for _, c := range []struct {
		all        []protocol.ProductThere
		named, say string
		want       string
	}{
		{nil, "", "1\n", ""},
		{[]protocol.ProductThere{one}, "", "", "p1"},
		{[]protocol.ProductThere{one, two}, "", "2\n", "p2"},
		{[]protocol.ProductThere{one, two}, "", "", ""},
		{[]protocol.ProductThere{one, two}, "blog", "", "p2"},
		{[]protocol.ProductThere{one, two}, "other", "1\n", ""},
		{[]protocol.ProductThere{one, two, three}, "Shop", "", ""},
		{[]protocol.ProductThere{one, two, three}, "p3", "", "p3"},
		{[]protocol.ProductThere{one, two, waits}, "", "", "p4"},
		{[]protocol.ProductThere{one, two, waits}, "Blog", "", "p2"},
	} {
		got, err := App{Terminal: typing(c.say)}.which(t.Context(), c.all, c.named, "Which?")
		if got.ID != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%+v: %+v, %v", c, got, err)
		}
	}
}

// Without a set up computer, without a connection to GitHub and in a build from source, "status" is as before.
func TestStatusSaysWhenThereIsANewerVersion(t *testing.T) {
	r := set(t)
	asked, latest, broken := 0, "0.2.0", error(nil)
	r.App.Newest = func(context.Context) (string, error) { asked++; return latest, broken }
	has(t, r.must("status"), "Not set up", "There is a newer version: 0.2.0", "/releases/tag/v0.2.0")

	for _, one := range []struct {
		latest string
		broken error
	}{{"0.1.0", nil}, {"0.0.9", nil}, {"0.2.0", errors.New("no connection")}} {
		latest, broken = one.latest, one.broken
		if said := r.must("status"); strings.Contains(said, "newer") {
			t.Errorf("latest %s, %v: %s", one.latest, one.broken, said)
		}
	}

	asked, latest, broken = 0, "0.2.0", nil
	r.App.Version = "0.1.0-dev"
	if said := r.must("status"); strings.Contains(said, "newer") || asked != 0 {
		t.Errorf("a build from source asked %d times: %s", asked, said)
	}
}
