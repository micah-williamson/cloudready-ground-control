// Package protocol has the messages between Outpost and CloudReady. PROTOCOL.md says what each of them means and how they are sent.
//
// It is the list of all that CloudReady can ask of this computer. Whatever isn't in here is refused: a message that nobody knows, a field too many, a
// field that is missing, and a value that doesn't fit. No message from CloudReady has a command, a path or a setting in it.
package protocol

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Version is the number of the protocol. Every change of a message is a new number. With a CloudReady that doesn't know this one, Outpost still speaks
// those before it, down to Oldest.
const (
	Version = 4 // Interrupt, Notify and Wake are new
	Waking  = 4
	Needing = 3 // Needs, Blocked and Choose are new
	Oldest  = 2
)

// The most bytes that one message can have.
const (
	MaxFromServer   = 16 << 10
	MaxFromComputer = 128 << 10
)

// MaxExact is how many characters of a command or a file name can be shown to the person. What is longer is never cut: Outpost refuses it
// without asking, because nobody can allow what they don't see.
const MaxExact = 16_000

// MaxAsks is how many things one agent can ask the person at once. CloudReady takes no more than that.
const MaxAsks = 20

const (
	maxName    = 200
	maxAccount = 320
	maxFolder  = 400
	maxVersion = 40
	maxAgents  = 100
	// MaxTerminals is how many agents in terminals CloudReady is told of.
	MaxTerminals = 100
	maxLasts     = 60 * 60 * 1000
)

// FromServer is a message that CloudReady sends.
type FromServer interface {
	Message
	fromServer()
}

// FromComputer is a message that Outpost sends.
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

// Connected is the first message on a connection. Connection goes in the address that Outpost sends its own messages to.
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
	// Takes is the agent in a terminal that this one takes over from: one of those that this computer named in Terminals. Empty for none.
	Takes string `json:"takes"`
}

// Product says which one, and what to call it. Where on this computer its project is, only the computer knows.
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

// Interrupt says that the person sent the agent a message to read now, while it does something else. The message isn't in it: the agent gets that from
// its chat.
type Interrupt struct {
	Start string `json:"start"`
}

// Notify says that the person sent the agent any other message, while it does something else. It stops nothing, and the message isn't in it either.
type Notify struct {
	Start string `json:"start"`
}

// End ends the program in a terminal that the agent of this start took over from. It can't name another one.
type End struct {
	Start string `json:"start"`
}

// Answer is what the person said to an Ask. It counts for that one request, once.
type Answer struct {
	Request string `json:"request"`
	Allow   bool   `json:"allow"`
}

// Choose is what the person chose for a Needs that is a Safeguard. It counts for that one, once.
type Choose struct {
	Request string `json:"request"`
	Choice  Choice `json:"choice"`
}

type Choice string

const (
	// SwitchModel has the message done by the other model that Claude Code offers.
	SwitchModel Choice = "switch-model"
	// KeepModel leaves the message undone. The person can write another one.
	KeepModel Choice = "keep-model"
)

// ---- From this computer

// Hello opens a connection, and says all that CloudReady knows about this computer.
type Hello struct {
	Protocol int `json:"protocol"`
	// The version of Outpost.
	Version string `json:"version"`
	Name    string `json:"name"`
	System  System `json:"system"`
	// The folder that all agents work in, as the person sees it, such as "~/dev". Empty while none is chosen.
	Folder      string      `json:"folder"`
	Permissions Permissions `json:"permissions"`
	Sandbox     Sandbox     `json:"sandbox"`
	// The agents that are here, and those that ended without CloudReady having heard it.
	Agents []AgentState `json:"agents"`
	// See Terminals.
	Terminals []string `json:"terminals"`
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
	// Stopped by the person, by CloudReady, or because Outpost ends.
	Stopped State = "stopped"
	// Failed: it couldn't start, or it broke.
	Failed State = "failed"
)

// Ends says that nothing comes after this state. Another agent for the chat takes a new Start.
func (s State) Ends() bool { return s == Declined || s == Stopped || s == Failed }

type Reason string

const (
	NoFolder     Reason = "no-folder"     // no folder is chosen on this computer
	FolderGone   Reason = "folder-gone"   // one is chosen, but it isn't there any more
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

// Needs says that an agent can't go on by itself, and why. What Claude Code says about it stays in the log on this computer.
type Needs struct {
	Request string `json:"request"`
	Start   string `json:"start"`
	Kind    Need   `json:"kind"`
	// Resets is when the limit is over, such as "2026-12-23T18:00:00Z". Only with UsageLimit, and only when Claude Code says it.
	Resets string `json:"resets,omitzero"`
}

type Need string

const (
	// Safeguard: the safeguards of Claude flagged a message. The person says with a Choose what happens, and nothing does until then.
	Safeguard Need = "safeguard"
	// UsageLimit: the account can't use Claude Code for now.
	UsageLimit Need = "usage-limit"
	// TurnFailed: a turn ended with an error, so the last message may not be done.
	TurnFailed Need = "turn-failed"
	// Unknown: it waits for something that Outpost doesn't know.
	Unknown Need = "unknown"
)

// Withdraw takes a request or a Needs back, such as when the turn of the agent was interrupted. An answer that comes after that counts for nothing.
type Withdraw struct {
	Request string `json:"request"`
}

// NewKey asks for a Key: the agent lost its chat, or was approved after its key was over.
type NewKey struct {
	Start string `json:"start"`
}

// Wake asks for the listen of the agent to come back: something that it left in the background is over, and Claude Code only tells it that then.
type Wake struct {
	Start string `json:"start"`
}

// Terminals are the agents of this person that run in terminals on this computer, connected to this CloudReady and in the folder of the agents. It is
// always all of them, each time that they change. Each is the SHA-256 of the key that it connected with, in hex. That opens nothing: only CloudReady
// knows which chat it belongs to, and nobody can get back to the key from it.
type Terminals struct {
	Terminals []string `json:"terminals"`
}

// Blocked are the agents in terminals that wait for something which can only be answered there. It is always all of them, each time that they change and
// on each new connection. They can also be outside of the folder of the agents, so one that is in here and not in Terminals can't be taken over from.
type Blocked struct {
	Terminals []BlockedTerminal `json:"terminals"`
}

type BlockedTerminal struct {
	// The hash, as in Terminals.
	Terminal string `json:"terminal"`
	Waits    Waits  `json:"waits"`
}

type Waits string

const (
	WaitsPermission Waits = "permission" // to be allowed something
	WaitsInput      Waits = "input"      // for an answer to a question of the agent
	WaitsDialog     Waits = "dialog"     // on a dialog of Claude Code itself
	WaitsOther      Waits = "other"
)

// Ended is what became of an End.
type Ended struct {
	Start string `json:"start"`
	How   How    `json:"how"`
}

type How string

const (
	// Closed: it ended because of this.
	Closed How = "ended"
	// Gone: it had ended before.
	Gone How = "gone"
	// NotClosed: it is still there, or it wasn't asked to end, because it isn't certain that it is the right one.
	NotClosed How = "failed"
)

// Alive is the sign of life.
type Alive struct{}

// ---- Setting up. Plain requests, each with one answer

// Look asks whose setup key this is. The key can still be used after that.
type Look struct {
	Key string `json:"key"`
	// The one that Outpost asks with, so that CloudReady answers in its words.
	Protocol int `json:"protocol"`
}

// Looked is what the person has to see before this computer connects.
type Looked struct {
	Account string `json:"account"`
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
func (Interrupt) kind() string { return "interrupt" }
func (Notify) kind() string    { return "notify" }
func (End) kind() string       { return "end" }
func (Answer) kind() string    { return "answer" }
func (Choose) kind() string    { return "choose" }

func (Connected) fromServer() {}
func (Start) fromServer()     {}
func (Key) fromServer()       {}
func (Name) fromServer()      {}
func (Stop) fromServer()      {}
func (Interrupt) fromServer() {}
func (Notify) fromServer()    {}
func (End) fromServer()       {}
func (Answer) fromServer()    {}
func (Choose) fromServer()    {}

func (Hello) kind() string     { return "hello" }
func (Agent) kind() string     { return "agent" }
func (AskPerson) kind() string { return "ask" }
func (Needs) kind() string     { return "needs" }
func (Withdraw) kind() string  { return "withdraw" }
func (NewKey) kind() string    { return "new-key" }
func (Wake) kind() string      { return "wake" }
func (Terminals) kind() string { return "terminals" }
func (Blocked) kind() string   { return "blocked" }
func (Ended) kind() string     { return "ended" }
func (Alive) kind() string     { return "alive" }

func (Hello) fromComputer()     {}
func (Agent) fromComputer()     {}
func (AskPerson) fromComputer() {}
func (Needs) fromComputer()     {}
func (Withdraw) fromComputer()  {}
func (NewKey) fromComputer()    {}
func (Wake) fromComputer()      {}
func (Terminals) fromComputer() {}
func (Blocked) fromComputer()   {}
func (Ended) fromComputer()     {}
func (Alive) fromComputer()     {}

// ---- What fits

var (
	idForm         = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	keyForm        = regexp.MustCompile(`^[a-z0-9]{32,64}$`)
	credentialForm = regexp.MustCompile(`^gc_[A-Za-z0-9_-]{43}$`)
	hashForm       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	codeForm       = regexp.MustCompile(`^[A-Z]{4}-[0-9]{4}$`)
	timeForm       = regexp.MustCompile(`^20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
)

func matches(name string, form *regexp.Regexp, value string) error {
	if !form.MatchString(value) {
		return fmt.Errorf("%s doesn't fit", name) // without the value: it can be a key
	}
	return nil
}

func id(name, value string) error { return matches(name, idForm, value) }

func hash(name, value string) error { return matches(name, hashForm, value) }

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
	return first(id("start", m.Start), id("chat", m.Chat), line("name", m.Name, 0, maxName), m.Product.check(), key(m.Key, m.Lasts), m.takes())
}
func (m Start) takes() error {
	if m.Takes == "" {
		return nil
	}
	return hash("takes", m.Takes)
}
func (p Product) check() error {
	return first(id("product", p.ID), line("the name of the product", p.Name, 1, maxName))
}
func (m Key) check() error       { return first(id("start", m.Start), key(m.Key, m.Lasts)) }
func (m Name) check() error      { return first(id("start", m.Start), line("name", m.Name, 0, maxName)) }
func (m Stop) check() error      { return id("start", m.Start) }
func (m Interrupt) check() error { return id("start", m.Start) }
func (m Notify) check() error    { return id("start", m.Start) }
func (m End) check() error       { return id("start", m.Start) }
func (m Answer) check() error    { return id("request", m.Request) }
func (m Choose) check() error {
	return first(id("request", m.Request), oneOf("choice", m.Choice, SwitchModel, KeepModel))
}

func (m Hello) check() error {
	return first(
		between("protocol", m.Protocol, Oldest, Version),
		line("version", m.Version, 1, maxVersion),
		line("name", m.Name, 1, maxName),
		m.System.check(),
		line("folder", m.Folder, 0, maxFolder),
		m.Permissions.Check(),
		oneOf("sandbox", m.Sandbox, SandboxOn, SandboxOff, SandboxNone),
		each("agents", m.Agents, 0, maxAgents, AgentState.check),
		Terminals{m.Terminals}.check(),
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
func (m Needs) check() error {
	return first(id("request", m.Request), id("start", m.Start), oneOf("kind", m.Kind, Safeguard, UsageLimit, TurnFailed, Unknown), m.resets())
}
func (m Needs) resets() error {
	if m.Resets == "" {
		return nil
	}
	if m.Kind != UsageLimit {
		return fmt.Errorf("only a usage limit resets")
	}
	if _, err := time.Parse(time.RFC3339, m.Resets); err != nil {
		return fmt.Errorf("resets isn't a time")
	}
	return matches("resets", timeForm, m.Resets)
}
func (m Withdraw) check() error { return id("request", m.Request) }
func (m NewKey) check() error   { return id("start", m.Start) }
func (m Terminals) check() error {
	return each("terminals", m.Terminals, 0, MaxTerminals, func(one string) error { return hash("one", one) })
}
func (m Blocked) check() error {
	return each("terminals", m.Terminals, 0, MaxTerminals, func(one BlockedTerminal) error {
		return first(hash("terminal", one.Terminal), oneOf("waits", one.Waits, WaitsPermission, WaitsInput, WaitsDialog, WaitsOther))
	})
}
func (m Ended) check() error {
	return first(id("start", m.Start), oneOf("how", m.How, Closed, Gone, NotClosed))
}
func (m Wake) check() error { return id("start", m.Start) }
func (Alive) check() error  { return nil }

func (m Look) check() error {
	return first(matches("key", keyForm, m.Key), between("protocol", m.Protocol, Oldest, Version))
}
func (m Looked) check() error { return line("account", m.Account, 1, maxAccount) }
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
func (m Speaks) check() error {
	return each("speaks", m.Speaks, 1, 100, func(n int) error { return between("speaks", n, 1, 1_000_000) })
}
