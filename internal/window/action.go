package window

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Do is what someone pressed. These are all the things that the window can ask for.
type Do string

const (
	OpenSite     Do = "open-site"     // CloudReady, in the browser of the person
	OpenChat     Do = "open-chat"     // ID is the agent
	OpenPage     Do = "open-page"     // ID is the agent
	Stop         Do = "stop"          // ID is the agent
	StopAll      Do = "stop-all"      //
	Migrate      Do = "migrate"       // ID is the terminal
	TryAgain     Do = "try-again"     // connect now
	LogIn        Do = "log-in"        //
	LogOut       Do = "log-out"       //
	Quit         Do = "quit"          //
	Answer       Do = "answer"        // ID is the question, Value the answer, and Items what was chosen in it
	ChooseFolder Do = "choose-folder" // opens the question of the system for a folder. ID is the product, or the question with a Pick
	Set          Do = "set"           // ID is the setting, and Value what it is from now on
	Limit        Do = "limit"         // Value is the number
	Rename       Do = "rename"        // Value is the new name
	AddSite      Do = "add-site"      // ID is one of the refused websites
)

// Action is one press. It never has an address, a path or a command in it: it names something that the State has, and the program looks up what that is.
type Action struct {
	Do    Do       `json:"do"`
	ID    string   `json:"id,omitempty"`
	Value string   `json:"value,omitempty"`
	Items []string `json:"items,omitempty"`
}

// LongestName is how many characters the name of an Outpost can have.
const LongestName = 60

// has says which fields an action has, as "id", "value" and "items". Only Items can be left out.
var has = map[Do]string{
	OpenSite: "", OpenChat: "id", OpenPage: "id", Stop: "id", StopAll: "", Migrate: "id", TryAgain: "", LogIn: "", LogOut: "", Quit: "",
	Answer: "id value items", ChooseFolder: "id", Set: "id value", Limit: "value", Rename: "value", AddSite: "id",
}

func (a Action) check() error {
	fields, known := has[a.Do]
	if !known {
		return fmt.Errorf("the window can't ask for %q", a.Do)
	}
	for _, f := range []struct {
		name string
		is   bool
	}{{"id", a.ID != ""}, {"value", a.Value != ""}} {
		if f.is != strings.Contains(fields, f.name) {
			return fmt.Errorf("the %s of %q is wrong", f.name, a.Do)
		}
	}
	if len(a.Items) > 0 && !strings.Contains(fields, "items") {
		return fmt.Errorf("%q has no items", a.Do)
	}
	return nil
}

var errGone = errors.New("it isn't in the window any more")

// Allows says whether an action is about something that this State has, and that can be pressed in it. The program asks before it does anything, so the
// window can't do more than what it shows.
func (s State) Allows(a Action) error {
	if err := a.check(); err != nil {
		return err
	}
	if s.Ending {
		return errGone
	}
	ok := false
	switch a.Do {
	case OpenSite, Quit:
		ok = true
	case OpenChat, OpenPage, Stop:
		one := s.agent(a.ID)
		ok = one != nil && (a.Do != OpenChat || one.Chat) && (a.Do != OpenPage || one.Page)
	case StopAll, LogOut:
		ok = !s.Settings.Off
	case Migrate:
		ok = slices.ContainsFunc(s.Terminals, func(t Terminal) bool { return t.ID == a.ID })
	case TryAgain, LogIn:
		ok = s.Trouble != nil && s.Trouble.Button != nil && s.Trouble.Button.Do == a.Do
	case Answer:
		q := s.question(a.ID)
		ok = q != nil && q.takes(a)
	case ChooseFolder:
		q := s.Question
		ok = q != nil && (q.ID == a.ID && q.Pick != nil || in(q.Folders, a.ID)) || in(s.Settings.Folders, a.ID) && !s.Settings.Locked
	case Set:
		for _, g := range s.Settings.Groups {
			for _, one := range g.Settings {
				ok = ok || one.ID == a.ID && !one.Gray && !s.Settings.Locked && slices.ContainsFunc(one.Values, func(v Value) bool { return v.Value == a.Value })
			}
		}
	case Limit:
		n, err := strconv.Atoi(a.Value)
		ok = err == nil && n >= 1 && n <= s.Settings.MostAgents && !s.Settings.Locked
	case Rename:
		ok = strings.TrimSpace(a.Value) == a.Value && utf8.RuneCountInString(a.Value) <= LongestName && !s.Settings.Locked
	case AddSite:
		ok = slices.Contains(s.Settings.Refused, a.ID) && !s.Settings.Locked
	}
	if !ok {
		return errGone
	}
	return nil
}

func in(folders []Folder, id string) bool {
	return slices.ContainsFunc(folders, func(f Folder) bool { return f.ID == id })
}

func (s State) agent(id string) *Agent {
	all := s.Needs
	for _, p := range s.Products {
		all = append(all[:len(all):len(all)], p.Agents...)
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i]
		}
	}
	return nil
}

func (s State) question(id string) *Question {
	if s.Question != nil && s.Question.ID == id {
		return s.Question
	}
	for i := range s.Asks {
		if s.Asks[i].ID == id {
			return &s.Asks[i]
		}
	}
	return nil
}

// takes says whether this can be an answer: one that is offered, with items that are there, each once.
func (q Question) takes(a Action) bool {
	seen := map[string]bool{}
	for _, id := range a.Items {
		if seen[id] || !slices.ContainsFunc(q.Items, func(i Item) bool { return i.ID == id }) {
			return false
		}
		seen[id] = true
	}
	return slices.ContainsFunc(q.Answers, func(c Choice) bool { return c.Value == a.Value && (!c.Counts || len(a.Items) > 0) })
}
