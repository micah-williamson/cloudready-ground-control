package control_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// needs are those that CloudReady heard of, also the same one again.
func (r *trial) needs() (all []protocol.Needs) {
	for _, m := range r.server.Got() {
		if n, ok := m.(protocol.Needs); ok {
			all = append(all, n)
		}
	}
	return all
}

func (r *trial) need(n int) protocol.Needs {
	r.t.Helper()
	fake.Eventually(r.t, "another need", func() bool { return len(r.needs()) >= n })
	return r.needs()[n-1]
}

type chosen struct {
	choice protocol.Choice
	err    error
}

func choosing(a *fake.Agent, ctx context.Context) <-chan chosen {
	came := make(chan chosen, 1)
	go func() {
		choice, err := a.Host.Choose(ctx)
		came <- chosen{choice, err}
	}()
	return came
}

func still(t *testing.T, came <-chan chosen) {
	t.Helper()
	select {
	case one := <-came:
		t.Fatalf("nobody chose, and it got %+v", one)
	case <-time.After(50 * time.Millisecond):
	}
}

func running(t *testing.T, r *trial) *fake.Agent {
	t.Helper()
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.states("start_1", "starting running")
	return a
}

func TestThePersonChooses(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	a := running(t, r)
	for i, choice := range []protocol.Choice{protocol.SwitchModel, protocol.KeepModel} {
		came := choosing(a, t.Context())
		n := r.need(i + 1)
		if n.Kind != protocol.Safeguard || n.Start != "start_1" || r.Look().Agents[0].Needs != protocol.Safeguard {
			t.Errorf("%+v", n)
		}
		// Neither of these is a choice for it
		r.server.Send(protocol.Answer{Request: n.Request, Allow: true})
		r.server.Send(protocol.Choose{Request: "request_other", Choice: protocol.SwitchModel})
		still(t, came)
		r.server.Send(protocol.Choose{Request: n.Request, Choice: choice})
		r.server.Send(protocol.Choose{Request: n.Request, Choice: protocol.SwitchModel}) // only the first one counts
		if one := <-came; one.choice != choice || one.err != nil {
			t.Errorf("%+v", one)
		}
		if n := count(r, protocol.Withdraw{Request: n.Request}); n != 0 {
			t.Error("withdrawn")
		}
	}
	// A choice isn't an answer to anything else
	q, got := request(r, a, t.Context(), "npm run deploy")
	r.server.Send(protocol.Choose{Request: q.Request, Choice: protocol.SwitchModel})
	over := a.Host.Needs(protocol.Unknown, time.Time{})
	n := r.need(3)
	r.server.Send(protocol.Choose{Request: n.Request, Choice: protocol.SwitchModel})
	select {
	case one := <-got:
		t.Errorf("a choice allowed something: %+v", one)
	case <-time.After(50 * time.Millisecond):
	}
	if r.Look().Agents[0].Needs != protocol.Unknown {
		t.Error("a choice ended something that has none")
	}
	over()
}

func TestAChoiceThatIsTakenBack(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	a := running(t, r)
	turn, interrupt := context.WithCancel(t.Context())
	came := choosing(a, turn)
	first := r.need(1)
	interrupt()
	if one := <-came; one.err == nil {
		t.Errorf("%+v", one)
	}
	fake.Eventually(t, "withdrawn", func() bool { return count(r, protocol.Withdraw{Request: first.Request}) == 1 })
	came = choosing(a, t.Context())
	second := r.need(2)
	a.Host.Needs(protocol.TurnFailed, time.Time{})
	third := r.need(3)
	r.server.Send(protocol.Stop{Start: "start_1"})
	if one := <-came; one.err == nil {
		t.Errorf("%+v", one)
	}
	r.states("start_1", "starting running stopped")
	for _, n := range []protocol.Needs{second, third} {
		if count(r, protocol.Withdraw{Request: n.Request}) != 1 {
			t.Errorf("not withdrawn once: %+v", n)
		}
	}
}

func TestNeedsWithoutAConnection(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	a := running(t, r)
	came := choosing(a, t.Context())
	n := r.need(1)
	resets := time.Date(2026, 12, 23, 19, 0, 0, 500, time.FixedZone("", 3600))
	over := a.Host.Needs(protocol.UsageLimit, resets)
	limit := r.need(2)
	if limit.Kind != protocol.UsageLimit || limit.Resets != "2026-12-23T18:00:00Z" {
		t.Errorf("%+v", limit)
	}
	r.server.Drop()
	r.server.Connected(2)
	fake.Eventually(t, "both again", func() bool { return count(r, n) == 2 && count(r, limit) == 2 })
	still(t, came)
	r.server.Send(protocol.Choose{Request: n.Request, Choice: protocol.KeepModel})
	if one := <-came; one.choice != protocol.KeepModel {
		t.Errorf("%+v", one)
	}
	over()
	over()
	fake.Eventually(t, "withdrawn", func() bool { return count(r, protocol.Withdraw{Request: limit.Request}) == 1 })
	r.server.Drop()
	r.server.Connected(3)
	fake.Never(t, "one that is over", func() bool { return len(r.needs()) > 4 })
}

func TestNeedsWithAnOlderCloudReady(t *testing.T) { // the fake one complains about each message that it doesn't know
	r, f, _ := setTerminals(t, nil)
	r.server.Connected(1)
	a := running(t, r)
	came := choosing(a, t.Context())
	r.need(1)
	r.server.Speaks(protocol.Oldest) // such as after an update that was taken back
	r.server.Drop()
	if hello := r.server.Connected(2); hello.Protocol != protocol.Oldest {
		t.Errorf("%+v", hello)
	}
	if one := <-came; !errors.Is(one.err, agents.ErrCantAsk) {
		t.Errorf("%+v", one)
	}
	if _, err := a.Host.Choose(t.Context()); !errors.Is(err, agents.ErrCantAsk) {
		t.Error(err)
	}
	f.block(nil, protocol.BlockedTerminal{Terminal: hashA, Waits: protocol.WaitsDialog})
	over := a.Host.Needs(protocol.TurnFailed, time.Time{})
	fake.Never(t, "a need", func() bool { return len(r.needs()) > 1 })
	if r.Look().Agents[0].Needs != protocol.TurnFailed { // the menu has it all the same
		t.Error("it isn't shown on this computer")
	}
	// All else works as before
	q, got := request(r, a, t.Context(), "npm run deploy")
	r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
	if one := <-got; !one.allow {
		t.Errorf("%+v", one)
	}
	// Updated: it hears what is still open
	r.server.Speaks(protocol.Version)
	r.server.Drop()
	r.server.Connected(3)
	if again := r.need(2); again.Kind != protocol.TurnFailed {
		t.Errorf("%+v", again)
	}
	r.says(r.blocked, "[] [aa:dialog]")
	over()
}

// blocked is what CloudReady heard about blocked agents in terminals, without what came again.
func (r *trial) blocked() string {
	var all []string
	for _, m := range r.server.Got() {
		if m, ok := m.(protocol.Blocked); ok {
			var short []string
			for _, one := range m.Terminals {
				short = append(short, one.Terminal[:2]+":"+string(one.Waits))
			}
			all = append(all, "["+strings.Join(short, " ")+"]")
		}
	}
	return strings.Join(slices.Compact(all), " ")
}

func TestBlockedAgentsInTerminals(t *testing.T) {
	r, f, _ := setTerminals(t, nil)
	r.server.Connected(1)
	r.says(r.blocked, "[]")
	// Also the one outside of the folder, which can't be taken over from
	f.block(nil, protocol.BlockedTerminal{Terminal: hashA, Waits: protocol.WaitsPermission}, protocol.BlockedTerminal{Terminal: hashB, Waits: protocol.WaitsInput})
	r.says(r.blocked, "[] [aa:permission bb:input]")
	if r.named() != "" {
		t.Errorf("it offers others now: %s", r.named())
	}
	r.server.Send(taking(1, hashB))
	r.states("start_1", "failed:other")
	r.server.Drop()
	r.server.Connected(2)
	fake.Eventually(t, "all of them again", func() bool {
		sent := 0
		for _, m := range r.server.Got() {
			if b, ok := m.(protocol.Blocked); ok && len(b.Terminals) == 2 {
				sent++
			}
		}
		return sent == 2
	})
	// One that is blocked can be taken over from, and ends
	r.server.Send(taking(2, hashA))
	r.states("start_2", "starting running")
	f.block(nil, protocol.BlockedTerminal{Terminal: hashB, Waits: protocol.WaitsInput})
	r.server.Send(protocol.End{Start: "start_2"})
	r.says(r.ended, "start_2:ended")
	r.says(r.blocked, "[] [aa:permission bb:input] [bb:input]")
	// When Claude Code doesn't say it any more, nothing old stays
	f.block(errors.New("it doesn't say"))
	r.says(r.blocked, "[] [aa:permission bb:input] [bb:input] []")
	if n := strings.Count(r.log(), "it doesn't say"); n != 1 {
		t.Errorf("%d times in the log", n)
	}
	// Without any agent in a terminal, Claude Code isn't asked
	f.are()
	f.mu.Lock()
	f.reads = 0
	f.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	f.mu.Lock()
	f.reads = 0
	f.mu.Unlock()
	fake.Never(t, "a look for nothing", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.reads > 0 })
}
