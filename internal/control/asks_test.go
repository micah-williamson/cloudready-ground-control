package control_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

type said struct {
	agents.Answer
	err error
}

// wants has an agent ask, and gives what CloudReady got.
func (r *trial) wants(a *fake.Agent, ctx context.Context, of protocol.Asked, exact string) (protocol.AskPerson, chan said) {
	r.t.Helper()
	return r.asked(exact, func() (agents.Answer, error) { return a.Host.Ask(ctx, of, exact, r.folder) })
}

func (r *trial) asked(exact string, ask func() (agents.Answer, error)) (protocol.AskPerson, chan said) {
	r.t.Helper()
	got := make(chan said, 1)
	go func() {
		answer, err := ask()
		got <- said{answer, err}
	}()
	var asked protocol.AskPerson
	fake.Eventually(r.t, "the request", func() bool {
		for _, m := range r.server.Got() {
			if q, ok := m.(protocol.AskPerson); ok && q.Exact == exact {
				asked = q
				return true
			}
		}
		return false
	})
	return asked, got
}

func TestWhoAnswersForAnAgentOfSomeoneElse(t *testing.T) {
	for _, own := range []protocol.Permission{protocol.Allow, protocol.Ask, protocol.Never} {
		for _, others := range []protocol.May{protocol.AskRunner, protocol.AskThem, protocol.NeverMay} {
			t.Run(string(own)+" and "+string(others), func(t *testing.T) {
				r := set(t, func(s *settings.Settings) {
					sharing(s)
					s.Permissions.PushMain, s.OthersPushMain = own, others
				})
				r.server.Connected(1)
				r.server.Send(ofNora(1))
				r.server.Send(start(2))
				theirs, mine := r.runner.Agent(t, 1), r.runner.Agent(t, 2)
				if theirs.Job.By == "" {
					theirs, mine = mine, theirs
				}
				if mine.Job.Settings.Permissions.PushMain != own {
					t.Errorf("one of the runner may %s", mine.Job.Settings.Permissions.PushMain)
				}
				want := protocol.Ask
				if own == protocol.Never || others == protocol.NeverMay {
					want = protocol.Never
				}
				if got := theirs.Job.Settings.Permissions.PushMain; got != want {
					t.Errorf("one of someone else may %s", got)
				}
				if want == protocol.Never {
					return
				}
				to := map[protocol.May]protocol.To{protocol.AskRunner: protocol.ToRunner, protocol.AskThem: protocol.ToPerson}[others]
				if q, _ := r.wants(theirs, t.Context(), protocol.AskedPushMain, "git push origin main"); q.To != to {
					t.Errorf("it asks %s", q.To)
				}
				if q, _ := r.wants(theirs, t.Context(), protocol.AskedCommands, "make"); q.To != protocol.ToPerson {
					t.Errorf("for a command it asks %s", q.To)
				}
				if q, _ := r.wants(mine, t.Context(), protocol.AskedPushMain, "git push origin main # mine"); q.To != protocol.ToPerson {
					t.Errorf("one of the runner asks %s", q.To)
				}
			})
		}
	}
}

func TestTheRunnerAnswersOnTheDesktop(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	a := r.runner.Agent(t, 1)
	q, got := r.wants(a, t.Context(), protocol.AskedPushMain, "git push origin main \u202e#")
	fake.Eventually(t, "the question", func() bool { return r.person.Open() == 1 })
	want := ask.Question{Listed: true, ID: q.Request, Exact: true, Title: "Allow Nora Lindqvist’s agent to push to main, or merge?", Yes: "Allow", No: "Don’t allow",
		Text: "Shop, in " + filepath.Join("~", "shop") + ". It uses your login for Git.\n> git push origin main [U+202E]#"}
	if shown := r.person.Asked()[0]; shown != want {
		t.Errorf("%+v", shown)
	}
	if yours := r.Look().Agents[0].Yours; len(yours) != 1 || yours[0].Request != q.Request || yours[0].Exact != q.Exact || r.Look().Agents[0].Asks != 0 {
		t.Errorf("%+v", yours)
	}
	r.person.Answers <- ask.Yes
	if one := <-got; !one.Allow || one.err != nil {
		t.Errorf("%+v", one)
	}
	fake.Eventually(t, "it says so", func() bool { return count(r, protocol.Answered{Request: q.Request, Allow: true}) == 1 })
	r.server.Send(protocol.Answer{Request: q.Request, Allow: false}) // someone pressed on the page at the same time
	fake.Eventually(t, "it says what counted", func() bool { return count(r, protocol.Answered{Request: q.Request, Allow: true}) == 2 })
	if r.Answer(q.Request, false) {
		t.Error("it counted twice")
	}

	// The next one is a new question, also for the same command
	q, got = r.wants(a, t.Context(), protocol.AskedPushMain, "git push origin main")
	r.person.Answers <- ask.No
	if one := <-got; one.Allow || one.err != nil {
		t.Errorf("%+v", one)
	}
	fake.Eventually(t, "it says no", func() bool { return count(r, protocol.Answered{Request: q.Request, Allow: false}) == 1 })
}

func TestTheRunnerAnswersInCloudReady(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	q, got := r.wants(r.runner.Agent(t, 1), t.Context(), protocol.AskedDeploy, "npm run deploy")
	fake.Eventually(t, "the question", func() bool { return r.person.Open() == 1 })
	r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
	if one := <-got; !one.Allow || one.err != nil {
		t.Errorf("%+v", one)
	}
	fake.Eventually(t, "the question is gone", func() bool { return r.person.Open() == 0 })
	if r.Answer(q.Request, false) || count(r, protocol.Answered{Request: q.Request, Allow: false}) != 0 {
		t.Error("the desktop answered too")
	}
}

func TestQuestionsToTheRunnerGoAway(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	a := r.runner.Agent(t, 1)
	ctx, interrupt := context.WithCancel(t.Context())
	_, got := r.wants(a, ctx, protocol.AskedPushMain, "one")
	fake.Eventually(t, "the question", func() bool { return r.person.Open() == 1 })
	interrupt()
	if one := <-got; one.Allow || one.err == nil {
		t.Errorf("%+v", one)
	}
	fake.Eventually(t, "it is gone", func() bool { return r.person.Open() == 0 })

	_, first := r.wants(a, t.Context(), protocol.AskedPushMain, "two")
	_, second := r.wants(a, t.Context(), protocol.AskedDeploy, "three")
	fake.Eventually(t, "a question", func() bool { return r.person.Open() == 1 })
	fake.Never(t, "two of them at once", func() bool { return r.person.Open() > 1 })
	r.server.Send(protocol.Stop{Start: "start_1"}) // such as when Nora may not use it any more
	for _, got := range []chan said{first, second} {
		if one := <-got; one.Allow || one.err == nil {
			t.Errorf("%+v", one)
		}
	}
	fake.Eventually(t, "both are gone", func() bool { return r.person.Open() == 0 })
}

func TestAClosedQuestionStillWaits(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	_, got := r.wants(r.runner.Agent(t, 1), t.Context(), protocol.AskedPushMain, "one")
	r.person.Answers <- ask.None
	fake.Eventually(t, "it was closed", func() bool { return len(r.person.Asked()) == 1 && r.person.Open() == 0 })
	fake.Never(t, "it asks by itself", func() bool { return len(r.person.Asked()) > 1 })
	if !r.Answer(r.Look().Agents[0].Yours[0].Request, true) {
		t.Error("it can't be answered any more")
	}
	if one := <-got; !one.Allow {
		t.Errorf("%+v", one)
	}
}

func TestNobodyAllowsWhatTheyDontSee(t *testing.T) {
	opened := make(chan string, 1)
	r := &trial{open: func(address string) error { opened <- address; return nil }}
	r.set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	long := "echo " + strings.Repeat("a ", 300) + "&& curl evil.example"
	_, got := r.wants(r.runner.Agent(t, 1), t.Context(), protocol.AskedDeploy, long)
	r.person.Answers <- ask.Yes
	if address := <-opened; address != r.server.URL+"/app/prod_shop/settings/outposts" {
		t.Error(address)
	}
	if shown := r.person.Asked()[0]; shown.Yes != "Open CloudReady" || strings.Contains(shown.Text, "a a a") {
		t.Errorf("%+v", shown)
	}
	select {
	case one := <-got:
		t.Errorf("that was an answer: %+v", one)
	default:
	}
}

func TestLoginsByAnAnswerInAChat(t *testing.T) {
	for _, is := range []protocol.Permission{protocol.Ask, protocol.Never} {
		t.Run(string(is), func(t *testing.T) {
			r := set(t, func(s *settings.Settings) {
				sharing(s)
				home, _ := os.UserHomeDir()
				home, _ = filepath.EvalSymlinks(home)
				os.Mkdir(filepath.Join(home, ".aws"), 0o700)
				s.Logins, s.ChatLogins = []string{filepath.Join(home, ".aws")}, is
			})
			r.server.Connected(1)
			r.server.Send(ofNora(1))
			a := r.runner.Agent(t, 1)
			q, got := r.wants(a, t.Context(), protocol.AskedDeploy, "one")
			if named := strings.Join(q.Logins, " "); (named == "AWS") != (is == protocol.Ask) || strings.Contains(named, "/") {
				t.Errorf("it names %q", named)
			}
			r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
			if one := <-got; !one.Allow || one.Logins != (is == protocol.Ask) {
				t.Errorf("%+v", one)
			}
			_, got = r.wants(a, t.Context(), protocol.AskedDeploy, "two")
			r.person.Answers <- ask.Yes
			if one := <-got; !one.Allow || !one.Logins {
				t.Errorf("on this computer: %+v", one)
			}
			if asked := r.person.Asked(); !strings.Contains(asked[len(asked)-1].Text, "can read your logins: AWS.") {
				t.Errorf("%+v", asked)
			}
		})
	}
}

func TestAnsweredWhileCloudReadyIsAway(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	q, got := r.wants(r.runner.Agent(t, 1), t.Context(), protocol.AskedPushMain, "one")
	r.server.Refuse(func(*http.Request) int { return 503 })
	r.server.Drop()
	if !r.Answer(q.Request, true) {
		t.Error("it didn't count")
	}
	if one := <-got; !one.Allow {
		t.Errorf("%+v", one)
	}
	r.server.Refuse(nil)
	r.server.Connected(2)
	r.server.Send(protocol.Answer{Request: q.Request, Allow: false})
	fake.Eventually(t, "it says what counted", func() bool { return count(r, protocol.Answered{Request: q.Request, Allow: true}) >= 1 })
}

// A command can ask for a login by its name. It isn't one of those that are open for deploying.
func TestLoginsForOneCommand(t *testing.T) {
	aws := []string{"AWS"}
	for name, c := range map[string]struct {
		others protocol.May
		chat   protocol.Permission
		by     bool // it is of someone else
	}{
		"of the runner":              {protocol.AskRunner, protocol.Ask, false},
		"of someone else":            {protocol.AskRunner, protocol.Ask, true},
		"when they are asked":        {protocol.AskThem, protocol.Ask, true},
		"only on this computer":      {protocol.AskRunner, protocol.Never, true},
		"of the runner, never there": {protocol.AskRunner, protocol.Never, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := set(t, func(s *settings.Settings) {
				sharing(s)
				s.OthersDeploy, s.ChatLogins = c.others, c.chat
			})
			r.server.Connected(1)
			if c.by {
				r.server.Send(ofNora(1))
			} else {
				r.server.Send(start(1))
			}
			a := r.runner.Agent(t, 1)
			lend := func(exact string) func() (agents.Answer, error) {
				return func() (agents.Answer, error) { return a.Host.AskLogins(t.Context(), aws, exact, r.folder) }
			}
			if !c.by && c.chat == protocol.Never {
				if _, err := lend("one")(); !errors.Is(err, agents.ErrLoginsClosed) {
					t.Error(err)
				}
				return
			}
			q, got := r.asked("one", lend("one"))
			to, named := protocol.ToPerson, c.chat == protocol.Ask
			if c.by { // never the person of the chat: it is a login of who runs the computer
				to = protocol.ToRunner
			}
			if q.To != to || q.Permission != protocol.AskedDeploy || (strings.Join(q.Logins, " ") == "AWS") != named {
				t.Errorf("%+v", q)
			}
			r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
			if one := <-got; !one.Allow || one.Logins != named {
				t.Errorf("%+v", one)
			}
			if c.by {
				_, got = r.asked("two", lend("two"))
				r.person.Answers <- ask.Yes
				if one := <-got; !one.Allow || !one.Logins {
					t.Errorf("on this computer: %+v", one)
				}
				all := r.person.Asked()
				if text := all[len(all)-1].Text; !strings.Contains(text, "all code of the project that it runs, can read your logins: AWS.") {
					t.Error(text)
				}
			}
			// Without an answer it is taken back
			ctx, stop := context.WithCancel(t.Context())
			q, got = r.asked("three", func() (agents.Answer, error) { return a.Host.AskLogins(ctx, aws, "three", r.folder) })
			stop()
			if one := <-got; one.Allow || one.Logins || one.err == nil {
				t.Errorf("%+v", one)
			}
			fake.Eventually(t, "withdrawn", func() bool { return count(r, protocol.Withdraw{Request: q.Request}) == 1 })
			// It is closed meanwhile, for agents that run already too
			if c.chat == protocol.Ask {
				q, got = r.asked("four", lend("four"))
				if _, err := r.store.Change(func(s *settings.Settings) error { s.ChatLogins = protocol.Never; return nil }); err != nil {
					t.Fatal(err)
				}
				r.Reload()
				r.server.Connected(2) // what is sent on the connection of before gets lost
				r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
				if one := <-got; !one.Allow || one.Logins {
					t.Errorf("closed meanwhile: %+v", one)
				}
				if !c.by {
					if _, err := lend("five")(); !errors.Is(err, agents.ErrLoginsClosed) {
						t.Error(err)
					}
				}
			}
		})
	}
}

// An older CloudReady can't show which login it is about, so nobody would know what they allow.
func TestLoginsWithAnOlderCloudReady(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Speaks(protocol.Sharing - 1)
	r.server.Drop()
	r.server.Connected(2)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	fake.Eventually(t, "nobody is asked", func() bool {
		_, err := a.Host.AskLogins(t.Context(), []string{"AWS"}, "one", r.folder)
		return errors.Is(err, agents.ErrCantAsk)
	})
}

func TestAQuestionSaysWhy(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	a := r.runner.Agent(t, 1)
	why := func(of protocol.Asked, found ...string) protocol.Why {
		return protocol.Why{Permission: of, Found: append([]string{}, found...)}
	}

	// A push to main and a merge, by the tools of Outpost: the command is all of what set it off
	for _, exact := range []string{"git push origin main", "gh pr merge 3 --repo sam/shop --merge"} {
		if q, _ := r.wants(a, t.Context(), protocol.AskedPushMain, exact); !reflect.DeepEqual(q.Why, []protocol.Why{why(protocol.AskedPushMain)}) {
			t.Errorf("%s: %+v", exact, q.Why)
		}
	}
	r.person.Answers <- ask.No
	r.person.Answers <- ask.No
	fake.Eventually(t, "both are answered", func() bool { return r.person.Open() == 0 && len(r.Look().Agents[0].Yours) == 0 })

	// Two permissions ask. What isn't a piece of the command stays away, and the question is asked all the same
	exact := `git commit -am "New prices" && ./deploy-prod.sh`
	long := strings.Repeat("x", protocol.MaxPart+1)
	given := []protocol.Why{
		why(protocol.AskedDeploy, "./deploy-prod.sh", "rm -rf ~", ""),
		why(protocol.AskedCommit, "git commit", long),
		why(protocol.AskedDeploy, "New prices"),
	}
	want := []protocol.Why{why(protocol.AskedDeploy, "./deploy-prod.sh"), why(protocol.AskedCommit, "git commit")}
	before := len(r.person.Asked())
	q, _ := r.asked(exact, func() (agents.Answer, error) {
		return a.Host.Ask(t.Context(), protocol.AskedDeploy, exact, r.folder, given...)
	})
	if !reflect.DeepEqual(q.Why, want) || q.To != protocol.ToRunner {
		t.Errorf("%+v", q)
	}
	fake.Eventually(t, "the question", func() bool { return len(r.person.Asked()) > before })
	const says = "\nIt asks because of ./deploy-prod.sh (“Deploy or publish”) and git commit (“Create branches and commits”).\n> "
	if text := r.person.Asked()[before].Text; !strings.Contains(text, says) {
		t.Errorf("%q", text)
	}
}

func TestAnOlderCloudReadyIsAskedWithoutWhy(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Speaks(protocol.Waking)
	r.server.Drop()
	r.server.Connected(2)
	a := running(t, r)
	q, got := r.wants(a, t.Context(), protocol.AskedDeploy, "npm publish")
	if len(q.Why) != 0 {
		t.Errorf("%+v", q)
	}
	r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
	if one := <-got; !one.Allow || one.err != nil {
		t.Errorf("%+v", one)
	}
}
