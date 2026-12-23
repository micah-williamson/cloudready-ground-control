// Package protocol has the messages between Ground Control and CloudReady. PROTOCOL.md says what each of them means and how they are sent.
//
// It is the list of all that CloudReady can ask of this computer. Whatever isn't in here is refused: a message that nobody knows, a field too many, a
// field that is missing, and a value that doesn't fit. No message from CloudReady has a command, a path or a setting in it.
package protocol

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Version is the number of the protocol. Every change of a message is a new number.
const Version = 1

// The most bytes that one message can have.
const (
	MaxFromServer   = 16 << 10
	MaxFromComputer = 128 << 10
)

// MaxExact is how many characters of a command or a file name can be shown to the person. What is longer is never cut: Ground Control refuses it
// without asking, because nobody can allow what they don't see.
const MaxExact = 16_000

// MaxAsks is how many things one agent can ask the person at once. CloudReady takes no more than that.
const MaxAsks = 20

const (
	maxName     = 200
	maxAccount  = 320
	maxFolder   = 400
	maxVersion  = 40
	maxProducts = 200
	maxFolders  = 20
	maxAgents   = 100
	maxLasts    = 60 * 60 * 1000
)

// FromServer is a message that CloudReady sends.
type FromServer interface {
	Message
	fromServer()
}

// FromComputer is a message that Ground Control sends.
type FromComputer interface {
	Message
	fromComputer()
}

// Message is any of them.
type Message interface {
	kind() string
	check() error
}

// ---- From CloudReady

// Connected is the first message on a connection. Connection goes in the address that Ground Control sends its own messages to.
type Connected struct {
	Connection string `json:"connection"`
}

// Start asks for an agent for a chat. The same Start can arrive twice and starts one agent.
type Start struct {
	Start string `json:"start"`
	Chat  string `json:"chat"`
	// What the person sees in the menu. Empty while nothing was said in the chat.
	Name    string  `json:"name"`
	Product Product `json:"product"`
	// Connects one agent to the chat, once.
	Key string `json:"key"`
	// Milliseconds from now until the key stops working.
	Lasts int `json:"lasts"`
}

// Product says which one, and what to call it. Which folder that is, only this computer knows.
type Product struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Key is a new key for an agent that is here already. It only comes after a NewKey.
type Key struct {
	Start string `json:"start"`
	Key   string `json:"key"`
	Lasts int    `json:"lasts"`
}

// Name says that the chat is called something else now.
type Name struct {
	Start string `json:"start"`
	Name  string `json:"name"`
}

// Stop ends the agent.
type Stop struct {
	Start string `json:"start"`
}

// Answer is what the person said to an Ask. It counts for that one request, once.
type Answer struct {
	Request string `json:"request"`
	Allow   bool   `json:"allow"`
}

// ---- From this computer

// Hello opens a connection, and says all that CloudReady knows about this computer.
type Hello struct {
	Protocol int `json:"protocol"`
	// The version of Ground Control.
	Version string `json:"version"`
	Name    string `json:"name"`
	System  System `json:"system"`
	// The products that have a folder here.
	Products    []Folders   `json:"products"`
	Permissions Permissions `json:"permissions"`
	Sandbox     Sandbox     `json:"sandbox"`
	// The agents that are here, and those that ended without CloudReady having heard it.
	Agents []AgentState `json:"agents"`
}

// Folders are those of one product, as the person sees them, such as "~/dev/shop". An agent starts in the first.
type Folders struct {
	ID      string   `json:"id"`
	Folders []string `json:"folders"`
}

// Permissions are what the person chose, only to show it. They change on this computer and nowhere else.
type Permissions struct {
	NewChat     Permission `json:"newChat"`
	Edit        Permission `json:"edit"`
	Commands    Permission `json:"commands"`
	Internet    Permission `json:"internet"`
	Commit      Permission `json:"commit"`
	PullRequest Permission `json:"pullRequest"`
	PushMain    Permission `json:"pushMain"`
	Deploy      Permission `json:"deploy"`
}

type Permission string

const (
	Allow Permission = "allow"
	Ask   Permission = "ask"
	Never Permission = "never"
	// Listed is only for the internet: "Only these websites". Which those are stays on this computer.
	Listed Permission = "listed"
)

type System string

const (
	Linux   System = "linux"
	MacOS   System = "macos"
	Windows System = "windows"
)

type Sandbox string

const (
	SandboxOn  Sandbox = "on"
	SandboxOff Sandbox = "off"
	// SandboxNone is for a system that has none.
	SandboxNone Sandbox = "none"
)

// Agent says how the agent of a Start is doing, each time that this changes.
type Agent AgentState

type AgentState struct {
	Start string `json:"start"`
	State State  `json:"state"`
	// Only with Failed, and always then.
	Reason Reason `json:"reason,omitzero"`
}

type State string

const (
	// Waiting for the person to approve the chat on the desktop.
	Waiting State = "waiting"
	// Starting: it was approved, or needs no approval.
	Starting State = "starting"
	Running  State = "running"
	// Declined on the desktop.
	Declined State = "declined"
	// Stopped by the person, by CloudReady, or because Ground Control ends.
	Stopped State = "stopped"
	// Failed: it couldn't start, or it broke.
	Failed State = "failed"
)

// Ends says that nothing comes after this state. Another agent for the chat takes a new Start.
func (s State) Ends() bool { return s == Declined || s == Stopped || s == Failed }

type Reason string

const (
	NoFolder     Reason = "no-folder"     // the product has no folder on this computer
	FolderGone   Reason = "folder-gone"   // it has one, but that isn't there any more
	NotInstalled Reason = "not-installed" // Claude Code isn't on this computer
	Outdated     Reason = "outdated"      // Claude Code is too old
	NotLoggedIn  Reason = "not-logged-in" // Claude Code isn't logged in
	NoSandbox    Reason = "no-sandbox"    // the sandbox is on and doesn't work
	TooMany      Reason = "too-many"      // as many agents run as the person allows
	Crashed      Reason = "crashed"       // it ended by itself, also after it was started again
	Other        Reason = "other"         // the log on this computer says more
)

// AskPerson is a request that the person answers in the chat, for a permission that is set to Ask.
type AskPerson struct {
	Request string `json:"request"`
	Start   string `json:"start"`
	// The permission that is behind it.
	Permission Asked `json:"permission"`
	// The exact command, the file for Edit, or the name of the website for BrowserInternet. Never what the agent says about it.
	Exact string `json:"exact"`
	// Where it runs, as the person sees it.
	Folder string `json:"folder"`
}

// Asked is a permission that comes up in the chat. New chats are approved on the desktop, and nobody is asked about the internet of the agent.
type Asked string

const (
	AskedEdit        Asked = "edit"
	AskedCommands    Asked = "commands"
	AskedCommit      Asked = "commit"
	AskedPullRequest Asked = "pullRequest"
	AskedPushMain    Asked = "pushMain"
	AskedDeploy      Asked = "deploy"
	// AskedBrowserInternet is a website that the browser wants to open in which an agent shows its page.
	AskedBrowserInternet Asked = "browser-internet"
)

// Withdraw takes a request back, such as when the turn of the agent was interrupted. An answer that comes after that counts for nothing.
type Withdraw struct {
	Request string `json:"request"`
}

// NewKey asks for a Key: the agent lost its chat, or was approved after its key was over.
type NewKey struct {
	Start string `json:"start"`
}

// Alive is the sign of life.
type Alive struct{}

// ---- Setting up. Plain requests, each with one answer

// Look asks whose setup key this is. The key can still be used after that.
type Look struct {
	Key string `json:"key"`
}

// Looked is what the person has to see before this computer connects.
type Looked struct {
	Account string  `json:"account"`
	Product Product `json:"product"`
}

// Connect uses the setup key up. This computer makes its credential by itself, see NewCredential.
type Connect struct {
	Key        string `json:"key"`
	Credential string `json:"credential"`
	Name       string `json:"name"`
	System     System `json:"system"`
}

type ConnectedAs struct {
	Computer string `json:"computer"`
}

// LogIn asks for this computer to be logged in again. It makes its credential by itself here too, and that counts once the person said yes.
type LogIn struct {
	Credential string `json:"credential"`
	Name       string `json:"name"`
	System     System `json:"system"`
}

// LogInCode is where the person says yes, and the code that both sides show.
type LogInCode struct {
	Login string `json:"login"`
	Code  string `json:"code"`
	Lasts int    `json:"lasts"`
}

type LoggedInAs struct {
	Account  string `json:"account"`
	Computer string `json:"computer"`
}

// Products are those of the account that can have a folder here.
type Products struct {
	Products []ProductThere `json:"products"`
}

type ProductThere struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// A chat about it failed on this computer because it has no folder.
	Wanted bool `json:"wanted"`
}

// Speaks is what CloudReady answers when it doesn't speak the protocol of a Hello.
type Speaks struct {
	Speaks []int `json:"speaks"`
}

// ---- What they are called

func (Connected) kind() string { return "connected" }
func (Start) kind() string     { return "start" }
func (Key) kind() string       { return "key" }
func (Name) kind() string      { return "name" }
func (Stop) kind() string      { return "stop" }
func (Answer) kind() string    { return "answer" }

func (Connected) fromServer() {}
func (Start) fromServer()     {}
func (Key) fromServer()       {}
func (Name) fromServer()      {}
func (Stop) fromServer()      {}
func (Answer) fromServer()    {}

func (Hello) kind() string     { return "hello" }
func (Agent) kind() string     { return "agent" }
func (AskPerson) kind() string { return "ask" }
func (Withdraw) kind() string  { return "withdraw" }
func (NewKey) kind() string    { return "new-key" }
func (Alive) kind() string     { return "alive" }

func (Hello) fromComputer()     {}
func (Agent) fromComputer()     {}
func (AskPerson) fromComputer() {}
func (Withdraw) fromComputer()  {}
func (NewKey) fromComputer()    {}
func (Alive) fromComputer()     {}

// ---- What fits

var (
	idForm         = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	keyForm        = regexp.MustCompile(`^[a-z0-9]{32,64}$`)
	credentialForm = regexp.MustCompile(`^gc_[A-Za-z0-9_-]{43}$`)
	codeForm       = regexp.MustCompile(`^[A-Z]{4}-[0-9]{4}$`)
)

func matches(name string, form *regexp.Regexp, value string) error {
	if !form.MatchString(value) {
		return fmt.Errorf("%s doesn't fit", name) // without the value: it can be a key
	}
	return nil
}

func id(name, value string) error { return matches(name, idForm, value) }

func key(value string, lasts int) error {
	return first(matches("key", keyForm, value), between("lasts", lasts, 1, maxLasts))
}

func between(name string, value, least, most int) error {
	if value < least || value > most {
		return fmt.Errorf("%s has to be from %d to %d", name, least, most)
	}
	return nil
}

func text(name, value string, least, most int) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s isn't UTF-8", name)
	}
	if n := utf8.RuneCountInString(value); n < least || n > most {
		return fmt.Errorf("%s has to have %d to %d characters", name, least, most)
	}
	return nil
}

// line is text that people see on one line, so nothing in it can break the line or turn the writing direction.
func line(name, value string, least, most int) error {
	if strings.ContainsFunc(value, hidden) {
		return fmt.Errorf("%s has characters that don't belong in one line", name)
	}
	return text(name, value, least, most)
}

func hidden(r rune) bool {
	return r < 0x20 || r >= 0x7f && r <= 0x9f || r == 0x061c || r == 0x200e || r == 0x200f ||
		r >= 0x2028 && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

func oneOf[T ~string](name string, value T, all ...T) error {
	for _, v := range all {
		if v == value {
			return nil
		}
	}
	return fmt.Errorf("%s isn't one of %v", name, all)
}

func first(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func each[T any](name string, all []T, least, most int, check func(T) error) error {
	if err := between("the number of "+name, len(all), least, most); err != nil {
		return err
	}
	for _, one := range all {
		if err := check(one); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (m Connected) check() error { return id("connection", m.Connection) }
func (m Start) check() error {
	return first(id("start", m.Start), id("chat", m.Chat), line("name", m.Name, 0, maxName), m.Product.check(), key(m.Key, m.Lasts))
}
func (p Product) check() error {
	return first(id("product", p.ID), line("the name of the product", p.Name, 1, maxName))
}
func (m Key) check() error    { return first(id("start", m.Start), key(m.Key, m.Lasts)) }
func (m Name) check() error   { return first(id("start", m.Start), line("name", m.Name, 0, maxName)) }
func (m Stop) check() error   { return id("start", m.Start) }
func (m Answer) check() error { return id("request", m.Request) }

func (m Hello) check() error {
	return first(
		between("protocol", m.Protocol, Version, Version),
		line("version", m.Version, 1, maxVersion),
		line("name", m.Name, 1, maxName),
		m.System.check(),
		each("products", m.Products, 0, maxProducts, func(p Folders) error {
			return first(id("product", p.ID), each("folders", p.Folders, 1, maxFolders, func(f string) error { return line("folder", f, 1, maxFolder) }))
		}),
		m.Permissions.Check(),
		oneOf("sandbox", m.Sandbox, SandboxOn, SandboxOff, SandboxNone),
		each("agents", m.Agents, 0, maxAgents, AgentState.check),
	)
}

func (s System) check() error { return oneOf("system", s, Linux, MacOS, Windows) }

// Check says whether each permission has a value that it can have.
func (p Permissions) Check() error {
	return first(
		oneOf("newChat", p.NewChat, Allow, Ask),
		oneOf("edit", p.Edit, Allow, Ask, Never),
		oneOf("commands", p.Commands, Allow, Ask, Never),
		oneOf("internet", p.Internet, Allow, Listed, Never),
		oneOf("commit", p.Commit, Allow, Ask, Never),
		oneOf("pullRequest", p.PullRequest, Allow, Ask, Never),
		oneOf("pushMain", p.PushMain, Allow, Ask, Never),
		oneOf("deploy", p.Deploy, Allow, Ask, Never),
	)
}

func (m Agent) check() error { return AgentState(m).check() }
func (a AgentState) check() error {
	if err := first(id("start", a.Start), oneOf("state", a.State, Waiting, Starting, Running, Declined, Stopped, Failed)); err != nil {
		return err
	}
	if a.State != Failed {
		if a.Reason != "" {
			return fmt.Errorf("only an agent that failed has a reason")
		}
		return nil
	}
	return oneOf("reason", a.Reason, NoFolder, FolderGone, NotInstalled, Outdated, NotLoggedIn, NoSandbox, TooMany, Crashed, Other)
}

func (m AskPerson) check() error {
	return first(
		id("request", m.Request), id("start", m.Start),
		oneOf("permission", m.Permission, AskedEdit, AskedCommands, AskedCommit, AskedPullRequest, AskedPushMain, AskedDeploy, AskedBrowserInternet),
		text("exact", m.Exact, 1, MaxExact), line("folder", m.Folder, 1, maxFolder),
	)
}
func (m Withdraw) check() error { return id("request", m.Request) }
func (m NewKey) check() error   { return id("start", m.Start) }
func (Alive) check() error      { return nil }

func (m Look) check() error { return matches("key", keyForm, m.Key) }
func (m Looked) check() error {
	return first(line("account", m.Account, 1, maxAccount), m.Product.check())
}
func (m Connect) check() error {
	return first(matches("key", keyForm, m.Key), matches("credential", credentialForm, m.Credential), line("name", m.Name, 1, maxName), m.System.check())
}
func (m ConnectedAs) check() error { return id("computer", m.Computer) }
func (m LogIn) check() error {
	return first(matches("credential", credentialForm, m.Credential), line("name", m.Name, 1, maxName), m.System.check())
}
func (m LogInCode) check() error {
	return first(id("login", m.Login), matches("code", codeForm, m.Code), between("lasts", m.Lasts, 1, maxLasts))
}
func (m LoggedInAs) check() error {
	return first(line("account", m.Account, 1, maxAccount), id("computer", m.Computer))
}
func (m Products) check() error {
	return each("products", m.Products, 0, 1000, func(p ProductThere) error { return Product{p.ID, p.Name}.check() })
}
func (m Speaks) check() error {
	return each("speaks", m.Speaks, 1, 100, func(n int) error { return between("speaks", n, 1, 1_000_000) })
}
