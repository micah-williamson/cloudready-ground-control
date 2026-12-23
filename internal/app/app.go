// Package app has the commands of Ground Control.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/agents"
	"github.com/micah-williamson/cloudready-ground-control/internal/ask"
	"github.com/micah-williamson/cloudready-ground-control/internal/background"
	"github.com/micah-williamson/cloudready-ground-control/internal/control"
	"github.com/micah-williamson/cloudready-ground-control/internal/journal"
	"github.com/micah-williamson/cloudready-ground-control/internal/link"
	"github.com/micah-williamson/cloudready-ground-control/internal/local"
	"github.com/micah-williamson/cloudready-ground-control/internal/newest"
	"github.com/micah-williamson/cloudready-ground-control/internal/private"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

// App is Ground Control with everything around it, so that tests can put something else there.
type App struct {
	Version string
	Out     io.Writer
	Store   settings.Store
	// Folder is where the command was typed.
	Folder  string
	Program string // the full path of this program
	// Administrator says that the command was given with the rights of one. Then it does nothing.
	Administrator bool
	Desktop       ask.Person
	Terminal      ask.Terminal
	Runner        agents.Runner
	Service       background.Service
	Icon          Icon
	Times         link.Times
	// Open shows an address in the browser.
	Open func(address string) error
	// Newest gives the version of the latest release. Without it, "status" doesn't look for a newer one.
	Newest func(context.Context) (string, error)
	// Problems says what the sandbox needs on this computer and doesn't have. Without it, nothing is checked here.
	Problems func(context.Context) []sandbox.Problem
	// PageProblems is the same for the window in which agents show pages.
	PageProblems func() []sandbox.Problem
}

// Icon is the one in the taskbar.
type Icon interface {
	// Show has it there until over is closed, and only returns then. It goes on without one where it can't be shown.
	Show(over <-chan struct{}, c *control.Control, quit func())
	// Missing says why there is none, or nothing when it is there.
	Missing() string
}

type command struct {
	name, about string
	do          func(App, context.Context, []string) error
}

func commands() []command {
	return []command{
		{"install", "Connect this computer to CloudReady. Copy the command with its key from there", App.install},
		{"add", "Let agents work in the folder you are in, for one of your products", App.add},
		{"permissions", "Show what agents may do, or change it, such as: permissions --deploy ask", App.permissions},
		{"websites", "Show the websites for \"Only these websites\", or change them, such as: websites --add example.com", App.websites},
		{"logins", "Show the logins that agents may read for deploying, or change them, such as: logins --add ~/.aws", App.logins},
		{"approve", "Answer for the new chats that wait for you", App.approve},
		{"status", "Show the connection, the agents and the settings", App.status},
		{"start", "Start Ground Control in the background", App.start},
		{"stop", "Stop Ground Control and its agents. It stays connected to your account", App.stop},
		{"login", "Log this computer in again, in your browser", App.login},
		{"logout", "Stop the agents and log this computer out. Folders and permissions stay", App.logout},
		{"uninstall", "Disconnect this computer, and delete the settings and the log", App.uninstall},
		{"run", "Run Ground Control in this terminal", App.run},
		{"version", "Show the version", func(a App, _ context.Context, _ []string) error { fmt.Fprintln(a.Out, a.Version); return nil }},
	}
}

// Do runs one command.
func (a App) Do(ctx context.Context, arguments []string) error {
	name, rest := "help", []string(nil)
	if len(arguments) > 0 {
		name, rest = arguments[0], arguments[1:]
	}
	if name == "help" || name == "-h" || name == "--help" {
		fmt.Fprint(a.Out, "Ground Control starts agents on this computer for your chats in CloudReady.\n\n")
		for _, c := range commands() {
			fmt.Fprintf(a.Out, "  %-12s %s\n", c.name, c.about)
		}
		return nil
	}
	for _, c := range commands() {
		if c.name != name {
			continue
		}
		if name != "version" && a.Administrator {
			return errors.New("Ground Control only runs as yourself, and not as an administrator or root")
		}
		if err := c.do(a, ctx, rest); !errors.Is(err, flag.ErrHelp) {
			return err
		}
		return nil
	}
	return fmt.Errorf("there is no command %q. Run \"ground-control help\"", name)
}

// flags reads those of a command, and refuses everything else.
func (a App) flags(name string, arguments []string, define func(*flag.FlagSet)) (*flag.FlagSet, error) {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(a.Out)
	if define != nil {
		define(set)
	}
	if err := set.Parse(arguments); err != nil {
		return nil, err
	}
	if set.NArg() > 0 {
		return nil, fmt.Errorf("%q isn't a setting of %q", set.Arg(0), name)
	}
	return set, nil
}

// choices adds the flags for the permissions and the sandbox. They only change what they are given for.
func choices(set *flag.FlagSet, into *[]func(*settings.Settings) error) {
	for _, c := range settings.Choices {
		set.Func(c.Flag, fmt.Sprintf("%s: %s", c.Label, c.Words()), func(value string) error {
			*into = append(*into, func(s *settings.Settings) error { return c.Set(s, value) })
			return c.Set(&settings.Settings{}, value)
		})
	}
	set.Func("sandbox", "Keep agents in the folder of their product: on, off", func(value string) error {
		*into = append(*into, func(s *settings.Settings) error { return s.SetSandbox(value) })
		return new(settings.Settings).SetSandbox(value)
	})
}

func each(s *settings.Settings, changes []func(*settings.Settings) error) error {
	for _, change := range changes {
		if err := change(s); err != nil {
			return err
		}
	}
	return nil
}

// decide asks on the desktop, or in the terminal when there is no desktop. Without an answer it never goes on.
func (a App) decide(ctx context.Context, q ask.Question) (bool, error) {
	ctx, done := context.WithTimeout(ctx, 10*time.Minute)
	defer done()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that no question stays that nobody waits for
	defer stop()
	fmt.Fprintf(a.Out, "Waiting for your answer, on your desktop or in this terminal: %s\n", q.Title)
	answer, err := ask.Either{a.Desktop, a.Terminal}.Ask(ctx, q)
	switch {
	case errors.Is(err, ask.ErrNobody):
		return false, errors.New("this has to be confirmed by a person, and there is no desktop or terminal to ask in. Run the command yourself in a terminal")
	case err != nil:
		return false, err
	case answer == ask.None:
		return false, errors.New("nobody answered, so nothing was done")
	}
	return answer == ask.Yes, nil
}

// ---- install

func (a App) install(ctx context.Context, arguments []string) error {
	var changes []func(*settings.Settings) error
	var key, server string
	_, err := a.flags("install", arguments, func(set *flag.FlagSet) {
		set.StringVar(&key, "key", "", "The key from CloudReady. It works once, for 10 minutes")
		set.StringVar(&server, "server", settings.Server, "The address of CloudReady, for one of your own")
		choices(set, &changes)
	})
	if err != nil {
		return err
	}
	if key == "" {
		return errors.New("--key is missing. Copy the command from CloudReady")
	}
	if err := settings.CheckServer(server); err != nil {
		return err
	}
	folder, err := a.Store.Usable(a.Folder)
	if err != nil {
		return err
	}
	// Broken settings stop it here, before the key is used up.
	if _, err := a.Store.Load(); err != nil && !errors.Is(err, settings.ErrNone) {
		return err
	}
	if credential, err := a.Store.Credential(); err != nil {
		return err
	} else if credential != "" {
		return errors.New("this computer is connected already. Run \"ground-control add\" in the folder of another product, or \"ground-control permissions\" to change what agents may do")
	}
	client := link.NewClient(server, "", a.Version)
	found, err := client.Look(ctx, key)
	if err != nil {
		return err
	}
	where := ""
	if server != settings.Server {
		where = " at " + server
	}
	text := fmt.Sprintf("The CloudReady account %s%s can then start agents here, in %s, with the permissions you chose.", found.Account, where, settings.Show(folder))
	// An agent can have run this, with something else than what the person chose
	chosen := settings.Defaults()
	if err := each(&chosen, changes); err != nil {
		return err
	}
	if chosen.Sandbox == protocol.SandboxOff && !noSandbox() {
		text += " These agents have no sandbox, so they can open whatever you can."
	}
	yes, err := a.decide(ctx, ask.Question{
		Title: "Connect this computer?",
		Text:  text,
		Yes: "Connect", No: "Cancel",
	})
	if err != nil {
		return err
	}
	if !yes {
		return errors.New("cancelled. This computer isn't connected")
	}

	if err := private.Folder(a.Store.Folder); err != nil {
		return err
	}
	credential := protocol.NewCredential()
	if err := client.Connect(ctx, protocol.Connect{Key: key, Credential: credential, Name: computer(), System: system()}); err != nil {
		return err
	}
	now, err := a.Store.Change(func(s *settings.Settings) error {
		fresh := settings.Defaults() // what isn't in the command gets its default
		fresh.Server, fresh.Account, fresh.MostAgents, fresh.Websites = server, found.Account, s.MostAgents, s.Websites
		if s.Account == found.Account && s.Server == server {
			fresh.Products = s.Products // logged in again. The folders of another account don't count for this one
		}
		if err := each(&fresh, changes); err != nil {
			return err
		}
		*s = fresh
		return s.Tie(found.Product, folder)
	})
	if err == nil {
		err = a.Store.LogIn(credential)
	}
	if err != nil { // nothing that CloudReady takes for connected stays behind
		link.NewClient(server, credential, a.Version).LogOut(ctx)
		return err
	}
	a.journal().Write("Connected to the account %s, with the folder %s for %s", found.Account, settings.Show(folder), found.Product.Name)
	fmt.Fprintf(a.Out, "This computer is connected to CloudReady as %s.\n%s works in %s.\n\n", found.Account, found.Product.Name, settings.Show(folder))
	a.show(now)
	a.advise(now)
	if err := a.start(ctx, nil); err != nil {
		return err
	}
	a.lacking(ctx, now)
	tied, _ := now.Product(found.Product.ID)
	return a.offer(ctx, now, []settings.Product{tied})
}

// lacking says what has to be done before agents can start, because they never do without the sandbox that the settings ask for, and before they can
// show a page. It only says it, and installs nothing.
func (a App) lacking(ctx context.Context, s settings.Settings) {
	if a.Problems == nil || s.Sandbox == protocol.SandboxOff {
		return
	}
	ctx, done := context.WithTimeout(ctx, 20*time.Second)
	defer done()
	problems := a.Problems(ctx)
	var pages []sandbox.Problem
	if a.PageProblems != nil && (s.BrowserLocalhost == settings.OwnPorts || s.BrowserLocalhost == settings.AllPorts) {
		pages = a.PageProblems()
	}
	if len(problems)+len(pages) == 0 {
		return
	}
	if noSandbox() {
		// There is no window for pages on such a computer either
		for _, p := range problems {
			fmt.Fprintf(a.Out, "\n%s. Agents start here without a sandbox.\n", p.What)
		}
		return
	}
	say := func(title string, list []sandbox.Problem) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintln(a.Out, "\n"+title)
		for _, p := range list {
			fmt.Fprintf(a.Out, "\n- %s\n", p.What)
			if p.Fix != "" {
				fmt.Fprintf(a.Out, "  To fix it, run:\n\n%s\n", p.Fix)
			}
		}
	}
	say("No agent can start yet, because the sandbox doesn't work on this computer:", problems)
	say("Agents can't show you pages in a window yet:", pages)
	fmt.Fprintln(a.Out, "\nGround Control doesn't change the system by itself. To check again: ground-control status")
}

// advise says what the settings don't prevent.
func (a App) advise(s settings.Settings) {
	fmt.Fprintln(a.Out)
	if s.Sandbox == protocol.SandboxOff || noSandbox() {
		fmt.Fprintln(a.Out, "Without the sandbox, an agent can open whatever you can, push to main with a script, and change these settings.")
	} else {
		fmt.Fprintln(a.Out, "The sandbox keeps commands in the folder. It catches mistakes and most tricks, but it isn't a guarantee.")
	}
	switch s.Permissions.Internet {
	case protocol.Allow:
		fmt.Fprintln(a.Out, "The internet is open, so an agent could send away what is in the folder, including keys.")
	case protocol.Listed:
		if s.Sandbox == protocol.SandboxOff || noSandbox() {
			fmt.Fprintln(a.Out, "\"Only these websites\" is part of the sandbox. Without it, agents reach all of the internet.")
		} else {
			fmt.Fprintln(a.Out, "Agents only reach the websites on your list: ground-control websites. Some of them take data, such as GitHub, so a script could still send\nsomething away there.")
		}
	}
	if !noSandbox() && s.NeedsLogins() && slices.ContainsFunc(s.Products, func(p settings.Product) bool { return len(p.Logins) > 0 }) {
		if s.Permissions.Deploy == protocol.Allow {
			fmt.Fprintln(a.Out, "Every command of an agent can read the logins that you opened for its product: ground-control logins")
		} else {
			fmt.Fprintln(a.Out, "A deploy command that you allow can read the logins that you opened for its product: ground-control logins")
		}
	}
	fmt.Fprintln(a.Out, "Pushing to main and deploying are recognised by their commands, and a script can hide those. So protect the main branch on GitHub, and keep\ndeploy keys out of the folder.")
}

func (a App) journal() *journal.Journal { return journal.Open(a.Store.Log()) }

// noSandbox is for computers where Ground Control has none: a Windows that is too old for it, and Windows Server. It only asks once, and not as
// this package starts, because the programs of the sandbox start it too.
var noSandbox = sync.OnceValue(func() bool { return !sandbox.Supported() })

func system() protocol.System {
	if runtime.GOOS == "darwin" {
		return protocol.MacOS
	}
	return protocol.System(runtime.GOOS)
}

func computer() string {
	name, _ := os.Hostname()
	if name = protocol.Line(strings.TrimSuffix(name, ".local"), 200); name == "" {
		return "computer"
	}
	return name
}

// ---- add

func (a App) add(ctx context.Context, arguments []string) error {
	var wanted string
	_, err := a.flags("add", arguments, func(set *flag.FlagSet) {
		set.StringVar(&wanted, "product", "", "The name or id of the product, when it can't be asked")
	})
	if err != nil {
		return err
	}
	folder, err := a.Store.Usable(a.Folder)
	if err != nil {
		return err
	}
	now, client, err := a.client()
	if err != nil {
		return err
	}
	there, err := client.Products(ctx)
	if err != nil {
		return err
	}
	product, err := a.which(ctx, there.Products, wanted, fmt.Sprintf("Which product is %s for?", settings.Show(folder)))
	if err != nil {
		return err
	}
	if now, err = a.Store.Change(func(s *settings.Settings) error { return s.Tie(product, folder) }); err != nil {
		return err
	}
	a.journal().Write("Added the folder %s for %s", settings.Show(folder), product.Name)
	tied, _ := now.Product(product.ID)
	fmt.Fprintf(a.Out, "%s works in:\n", product.Name)
	for _, one := range tied.Folders {
		fmt.Fprintf(a.Out, "  %s\n", settings.Show(one))
	}
	if err := a.poke(); err != nil {
		return err
	}
	return a.offer(ctx, now, []settings.Product{tied})
}

// client speaks as this computer.
func (a App) client() (settings.Settings, *link.Client, error) {
	now, err := a.Store.Load()
	if err != nil {
		return now, nil, err
	}
	credential, err := a.Store.Credential()
	if err == nil && credential == "" {
		err = errors.New("this computer isn't logged in. Run: ground-control login")
	}
	return now, link.NewClient(now.Server, credential, a.Version), err
}

// which product something is for: the one that was named, the only one that a chat waits for, the only one there is, or the one that the person picks.
func (a App) which(ctx context.Context, all []protocol.ProductThere, named, question string) (protocol.Product, error) {
	var found, waiting []protocol.Product
	var names []string
	for _, p := range all {
		product := protocol.Product{ID: p.ID, Name: p.Name}
		if named == "" || named == p.ID || strings.EqualFold(named, p.Name) {
			found = append(found, product)
			names = append(names, p.Name)
		}
		if p.Wanted {
			waiting = append(waiting, product)
		}
	}
	switch {
	case len(all) == 0:
		return protocol.Product{}, errors.New("there is no product in your account yet")
	case len(found) == 0:
		return protocol.Product{}, fmt.Errorf("there is no product %q in your account", named)
	case len(found) == 1:
		return found[0], nil
	case named != "":
		return protocol.Product{}, fmt.Errorf("there are %d products with that name. Use the id of one", len(found))
	case len(waiting) == 1:
		return waiting[0], nil
	}
	i, err := a.Terminal.Choose(ctx, question, names)
	if errors.Is(err, ask.ErrNobody) {
		return protocol.Product{}, fmt.Errorf("say which product with --product. There are: %s", strings.Join(names, ", "))
	}
	if err == nil && i < 0 {
		err = errors.New("nothing was chosen, so nothing was added")
	}
	if err != nil {
		return protocol.Product{}, err
	}
	return found[i], nil
}

// poke tells the Ground Control that runs that something is different. When none runs, the next one reads it anyway.
func (a App) poke() error {
	_, err := local.Ask(a.Store.Socket(), local.Reload, "", false)
	if errors.Is(err, local.ErrNotRunning) {
		fmt.Fprintln(a.Out, "Ground Control isn't running. Start it with: ground-control start")
		return nil
	}
	return err
}

// ---- permissions

func (a App) permissions(ctx context.Context, arguments []string) error {
	var changes []func(*settings.Settings) error
	if _, err := a.flags("permissions", arguments, func(set *flag.FlagSet) { choices(set, &changes) }); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		a.show(now)
		return nil
	}
	before := now
	if now, err = a.Store.Change(func(s *settings.Settings) error { return each(s, changes) }); err != nil {
		return err
	}
	a.journal().Write("Changed the permissions: %s", strings.Join(arguments, " "))
	a.show(now)
	a.advise(now)
	fmt.Fprintln(a.Out, "\nThis counts for agents that start from now on. Those that run keep what they had.")
	a.lacking(ctx, now)
	if err := a.poke(); err != nil {
		return err
	}
	if before.NeedsLogins() && before.Permissions.Deploy == now.Permissions.Deploy {
		return nil
	}
	return a.offer(ctx, now, now.Products)
}

// ---- websites

func (a App) websites(_ context.Context, arguments []string) error {
	var changes []func(*settings.Settings) error
	var said []string
	change := func(what string, do func(*settings.Settings, string) (string, error)) func(string) error {
		return func(text string) error {
			changes = append(changes, func(s *settings.Settings) error {
				entry, err := do(s, text)
				said = append(said, what+" "+entry)
				return err
			})
			return nil
		}
	}
	if _, err := a.flags("websites", arguments, func(set *flag.FlagSet) {
		set.Func("add", "A website that agents may reach, such as example.com, or *.example.com for all below it", change("Added", (*settings.Settings).AddWebsite))
		set.Func("remove", "A website that they may not reach any more", change("Removed", (*settings.Settings).RemoveWebsite))
	}); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		if now, err = a.Store.Change(func(s *settings.Settings) error { return each(s, changes) }); err != nil {
			return err
		}
		for _, line := range said {
			a.journal().Write("%s, for the websites that agents may reach", line)
			fmt.Fprintf(a.Out, "%s. This counts at once, also for agents that run.\n", line)
		}
	} else {
		for _, w := range now.Websites {
			fmt.Fprintln(a.Out, w)
		}
	}
	if now.Permissions.Internet != protocol.Listed || now.Sandbox == protocol.SandboxOff || noSandbox() {
		fmt.Fprintln(a.Out, "\nThe list doesn't count now. It does with the sandbox on, and with: ground-control permissions --internet listed")
	}
	return nil
}

func (a App) show(s settings.Settings) {
	line := func(label, value string) { fmt.Fprintf(a.Out, "  %-50s %s\n", label, value) }
	fmt.Fprintln(a.Out, "What agents may do:")
	for _, c := range settings.Choices {
		if !c.InSandbox() {
			line(c.Label, c.Word(c.Get(s)))
		}
	}
	fmt.Fprintln(a.Out, "Sandbox:")
	on := "On"
	if noSandbox() {
		on = "No sandbox on this system"
	} else if s.Sandbox == protocol.SandboxOff {
		on = "Off, so the ones below don't count"
	}
	line("Keep agents in the folder of their product", on)
	for _, c := range settings.Choices {
		if c.InSandbox() {
			line(c.Label, c.Word(c.Get(s)))
		}
	}
}

// ---- approve

func (a App) approve(ctx context.Context, arguments []string) error {
	if _, err := a.flags("approve", arguments, nil); err != nil {
		return err
	}
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err != nil {
		return err
	}
	waiting := 0
	for _, one := range said.State.Agents {
		if one.State != protocol.Waiting {
			continue
		}
		waiting++
		text := fmt.Sprintf("%s, in %s", one.Product, one.Folder)
		if one.Name != "" {
			text += fmt.Sprintf("\nThe chat is called %q.", one.Name)
		}
		answer, err := a.Terminal.Ask(ctx, ask.Question{Title: "Start an agent for a new chat?", Text: text, Yes: "Start", No: "Not now"})
		if errors.Is(err, ask.ErrNobody) {
			return errors.New("only a person can answer this. Run it yourself in a terminal")
		}
		if err != nil {
			return err
		}
		if answer == ask.None {
			return errors.New("not answered. The chat still waits")
		}
		done, err := local.Ask(a.Store.Socket(), local.Decide, one.Start, answer == ask.Yes)
		if err != nil {
			return err
		}
		if !done.Done {
			fmt.Fprintln(a.Out, "That chat doesn't wait any more.")
		}
	}
	if waiting == 0 {
		fmt.Fprintln(a.Out, "No chat waits for you.")
	}
	return nil
}

// ---- status

func (a App) status(ctx context.Context, arguments []string) error {
	if _, err := a.flags("status", arguments, nil); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "Ground Control %s\n", a.Version)
	defer a.sayNewer(a.lookForNewer(ctx))
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err != nil && !errors.Is(err, local.ErrNotRunning) {
		return err
	}
	running := err == nil
	now, broken := a.Store.Load()
	if errors.Is(broken, settings.ErrNone) {
		fmt.Fprintln(a.Out, "Not set up on this computer. Copy the setup command in CloudReady.")
		return nil
	}
	credential, _ := a.Store.Credential()
	switch {
	case credential == "":
		fmt.Fprintln(a.Out, "Not logged in. Log in with: ground-control login")
	case !running:
		fmt.Fprintln(a.Out, "Not running. Start it with: ground-control start")
	default:
		fmt.Fprintln(a.Out, connection(said.State))
		if said.NoIcon != "" {
			fmt.Fprintf(a.Out, "No icon in the taskbar: %s\n", said.NoIcon)
		} else {
			fmt.Fprintln(a.Out, "The icon is in the taskbar")
		}
	}
	if broken != nil {
		return broken
	}
	if running {
		fmt.Fprintf(a.Out, "\nAgents: %d\n", len(said.State.Agents))
		for _, one := range said.State.Agents {
			name := one.Name
			if name == "" {
				name = "New chat"
			}
			state := string(one.State)
			if one.State == protocol.Waiting {
				state = "waits for you. Run: ground-control approve"
			} else if one.Asks > 0 {
				state = "asks you something in the chat"
			}
			fmt.Fprintf(a.Out, "  %s, %s in %s: %s\n", name, one.Product, one.Folder, state)
		}
	}
	fmt.Fprintln(a.Out, "\nFolders:")
	for _, p := range now.Products {
		for _, folder := range p.Folders {
			fmt.Fprintf(a.Out, "  %s: %s\n", p.Name, settings.Show(folder))
		}
	}
	fmt.Fprintln(a.Out)
	a.show(now)
	fmt.Fprintf(a.Out, "\nSettings: %s\nLog:      %s\n", a.Store.File(), a.Store.Log())
	a.lacking(ctx, now)
	return nil
}

// lookForNewer asks for a newer version while "status" says the rest. What it gives is empty when there is none, or when that can't be seen,
// such as without a connection.
func (a App) lookForNewer(ctx context.Context) <-chan string {
	found := make(chan string, 1)
	if a.Newest == nil || newest.FromSource(a.Version) {
		found <- ""
		return found
	}
	go func() {
		latest, err := a.Newest(ctx)
		if err != nil || !newest.Newer(latest, a.Version) {
			latest = ""
		}
		found <- latest
	}()
	return found
}

func (a App) sayNewer(found <-chan string) {
	if latest := <-found; latest != "" {
		fmt.Fprintf(a.Out, "\nThere is a newer version: %s. Ground Control doesn't update by itself. See %s/tag/v%s\n", latest, newest.Releases, latest)
	}
}

func connection(s control.State) string {
	switch s.Link.State {
	case link.Connected:
		return "Connected to CloudReady as " + s.Settings.Account
	case link.Connecting:
		return "Connecting"
	case link.LoggedOut:
		return "Not logged in"
	case link.TooOld:
		return "Not connected: " + s.Link.Why
	}
	return "Not connected, trying again: " + s.Link.Why
}

// ---- start, run and stop

func (a App) start(ctx context.Context, arguments []string) error {
	if _, err := a.flags("start", arguments, nil); err != nil {
		return err
	}
	if _, err := a.Store.Load(); err != nil {
		return err
	}
	if _, err := local.Ask(a.Store.Socket(), local.Reload, "", false); errors.Is(err, local.ErrNotRunning) {
		err := a.Service.Install(a.Program)
		if errors.Is(err, background.ErrOnlyNow) {
			fmt.Fprintf(a.Out, "\nGround Control was started, but %v.\nAfter a restart, run: ground-control start\n", err)
		} else if err != nil {
			return fmt.Errorf("Ground Control couldn't be started: %w", err)
		}
	}
	// Whether it works is said here, and not only in a log.
	for end := time.Now().Add(10 * time.Second); ; {
		said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
		if err == nil && said.State.Link.State != link.Connecting {
			fmt.Fprintf(a.Out, "\nGround Control runs. %s.\n", connection(said.State))
			return nil
		}
		if time.Now().After(end) {
			if err != nil {
				return fmt.Errorf("Ground Control didn't start. The log may say why: %s", a.Store.Log())
			}
			fmt.Fprintln(a.Out, "\nGround Control runs, and is still connecting. See: ground-control status")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second / 5):
		}
	}
}

func (a App) run(ctx context.Context, arguments []string) error {
	if _, err := a.flags("run", arguments, nil); err != nil {
		return err
	}
	if _, err := a.Store.Load(); err != nil { // before the folder is made
		if !errors.Is(err, settings.ErrNone) {
			a.journal().Write("%v", err)
		}
		return err
	}
	if err := private.Folder(a.Store.Folder); err != nil {
		return err
	}
	unlock, err := private.TryLock(a.Store.Running())
	if errors.Is(err, private.ErrLocked) {
		return errors.New("Ground Control runs already")
	}
	if err != nil {
		return err
	}
	defer unlock()
	c, err := control.New(control.Config{
		Version: a.Version, Computer: computer(), System: system(), NoSandbox: noSandbox(), Store: a.Store, Journal: a.journal(), Runner: a.Runner,
		Desktop: a.Desktop, Times: a.Times,
	})
	if err != nil {
		return err
	}
	ctx, quit := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer quit()
	if err := local.Serve(ctx, a.Store.Socket(), c, a.Icon.Missing, quit); err != nil {
		return fmt.Errorf("other commands couldn't reach this Ground Control: %w", err)
	}
	over := make(chan struct{})
	go func() {
		defer close(over)
		c.Run(ctx)
	}()
	a.Icon.Show(over, c, quit)
	return nil
}

func (a App) stop(ctx context.Context, arguments []string) error {
	if _, err := a.flags("stop", arguments, nil); err != nil {
		return err
	}
	was, err := a.end(ctx)
	if err != nil {
		return err
	}
	if was {
		fmt.Fprintln(a.Out, "Ground Control and its agents stopped. Start it again with: ground-control start")
	} else {
		fmt.Fprintln(a.Out, "Ground Control isn't running.")
	}
	return nil
}

// end stops the one that runs, and waits until it is gone. It says whether there was one.
func (a App) end(ctx context.Context) (bool, error) {
	if _, err := os.Stat(a.Store.Folder); err != nil {
		return false, nil
	}
	_, err := local.Ask(a.Store.Socket(), local.Quit, "", false)
	if err != nil && !errors.Is(err, local.ErrNotRunning) {
		return false, err
	}
	was := err == nil // it can be gone before the first look at the lock
	if was {
		fmt.Fprintln(a.Out, "Stopping…")
	}
	for end := time.Now().Add(30 * time.Second); ; {
		unlock, err := private.TryLock(a.Store.Running())
		if err == nil {
			unlock()
			return was, nil
		}
		if !errors.Is(err, private.ErrLocked) {
			return was, err
		}
		was = true
		if time.Now().After(end) {
			return was, errors.New("Ground Control is still stopping its agents. Try again in a moment")
		}
		select {
		case <-ctx.Done():
			return was, ctx.Err()
		case <-time.After(time.Second / 10):
		}
	}
}

// ---- uninstall

func (a App) uninstall(ctx context.Context, arguments []string) error {
	if _, err := a.flags("uninstall", arguments, nil); err != nil {
		return err
	}
	if _, err := a.end(ctx); err != nil {
		return err
	}
	if err := a.Service.Remove(); err != nil {
		return err
	}
	// Broken settings or no connection must not keep anyone from uninstalling. Then the person ends the login in CloudReady.
	ended := true
	if credential, err := a.Store.Credential(); err != nil || credential != "" {
		_, client, err := a.client()
		if err == nil {
			err = client.LogOut(ctx)
		}
		ended = err == nil
	}
	if err := a.Store.Remove(); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "The settings, the login and the log of Ground Control are deleted from this computer.")
	if !ended {
		fmt.Fprintln(a.Out, "CloudReady couldn't be told. Press \"Disconnect\" at this computer in your account settings too.")
	}
	fmt.Fprintf(a.Out, "The last thing that is left is the program itself: %s\n", a.Program)
	return nil
}
