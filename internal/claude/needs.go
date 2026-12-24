package claude

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// When safeguards flag a message, Claude Code asks its host whether another model should do it. It only does that for a host that says that it knows this
// dialog, and with switchModelsOnFlag off: see settings.go. The names here are from Claude Code 2.1.357. Its documentation doesn't have them.
const (
	flagged     = "refusal_fallback_prompt"
	switchModel = "retry_fallback"
	keepModel   = "edit_prompt"
)

const (
	// grace is how long something unknown has to last. Claude Code goes on by itself after most of what it gets no answer to.
	grace = 3 * time.Second
	// again is how often a usage limit is tried, because it can be over earlier than Claude Code said, or it didn't say when.
	again = 30 * time.Minute
	// after is how long after its end a limit is tried, so that it isn't a moment too early.
	after = 30 * time.Second
	// checks is how often the clock on the wall is looked at. A timer stands still while the computer sleeps.
	checks = time.Minute
)

// limit is what Claude Code says about usage limits.
type limit struct {
	Status string `json:"status"`
	Resets int64  `json:"resetsAt"` // in seconds since 1970
}

// need tells the person, unless they know already. Only follow calls it.
func (s *session) need(kind protocol.Need, resets time.Time) {
	if s.needs[kind] == nil {
		s.needs[kind] = s.host.Needs(kind, resets)
	}
}

// fine takes it back. Without a kind, that is all of them.
func (s *session) fine(kinds ...protocol.Need) {
	if len(kinds) == 0 {
		kinds = slices.Collect(maps.Keys(s.needs))
	}
	for _, kind := range kinds {
		if over := s.needs[kind]; over != nil {
			over()
			delete(s.needs, kind)
		}
	}
}

// choose has the person say what happens with a flagged message, and gives that to Claude Code as it is. There is no other way to an answer: when nobody
// can be asked, the message isn't done, and no other model gets it.
func (s *session) choose(ctx context.Context, m message) {
	s.host.Log("The safeguards of Claude flagged a message. Claude Code asks whether %s should do it instead of %s", cmp.Or(m.Request.Payload.Fallback, "another model"), cmp.Or(m.Request.Payload.Original, "this one"))
	choice, err := s.host.Choose(ctx)
	if ctx.Err() != nil {
		return // Claude Code took it back
	}
	if err != nil {
		s.host.Log("Nobody could be asked about the flagged message, so it isn't done: %v", err)
		if errors.Is(err, agents.ErrCantAsk) {
			s.next("The safeguards of Claude flagged the last message, so it wasn't done, and no other model was used. Say that in the chat. Don't do that message. Then call listen again.")
		}
		s.answer(m.RequestID, map[string]any{"behavior": "cancelled"}, nil)
		return
	}
	result := keepModel
	if choice == protocol.SwitchModel {
		result = switchModel
		s.mu.Lock()
		s.switches++
		s.mu.Unlock()
	} else {
		s.next("The person chose that the last message isn't done, and will write another one. Don't do it. Call listen again.")
		s.mu.Lock()
		s.kept = true
		s.mu.Unlock()
	}
	s.answer(m.RequestID, map[string]any{"behavior": "completed", "result": result}, nil)
}

// chooses says whether the person has to choose what happens with a flagged message now. Claude Code takes that question back when another message for now
// comes.
func (s *session) chooses() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.choosing
}

// next is what it hears after this turn, in place of only being told to listen.
func (s *session) next(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.after = text
}

// tells is what the agent is told when it should listen again. It stays the same until the agent said something, because a turn can fail before that.
func (s *session) tells() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cmp.Or(s.after, "Call listen again.")
}

// resumes is what it is told after a usage limit instead. Nobody sends the message again that the limit stopped, because the chat says that it continues.
func (s *session) resumes() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cmp.Or(s.after, "A usage limit stopped you. If you were in the middle of something, or a message has no answer yet, look at how far it got and continue. "+
		"Then call listen again.")
}

// switched is about a switch to another model. One that the person didn't choose must not stay unsaid.
func (s *session) switched(m message) {
	s.host.Log("The safeguards of Claude flagged a message, and Claude Code switched from %s to %s", m.Original, m.Fallback)
	s.mu.Lock()
	chosen := s.switches > 0
	if chosen {
		s.switches--
	}
	s.mu.Unlock()
	if !chosen {
		s.say("The safeguards of Claude flagged a message, and Claude Code switched to another model by itself, from " + m.Original + " to " + m.Fallback + ". The person didn't choose that. Say it in the chat.")
	}
}

// wasKept says whether this turn ended because the person chose that a flagged message isn't done.
func (s *session) wasKept() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.kept
	s.kept = false
	return was
}

// holds says for how long Claude Code can't be waiting for something unknown yet. While the person is asked or a tool of Outpost works, it waits
// for that. After an answer it has as long to go on as after anything else.
func (s *session) holds(patient time.Duration) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.open) > 0 {
		return patient
	}
	return time.Until(s.replied.Add(patient))
}

// limited says whether a turn ended because of a usage limit. `last` is the error of the last thing that Claude Code said.
func (s *session) limited(m message, last string) bool {
	return m.APIError == "usage_limit_reached" || last == "billing_error" || last == "rate_limit" && s.limit.Status == "rejected"
}

// over is when the limit is over, or zero when that isn't known.
func (l limit) over() time.Time {
	at := time.Unix(l.Resets, 0)
	if l.Status != "rejected" || !at.After(time.Now()) {
		return time.Time{}
	}
	return at
}

// limits tells the person about a usage limit, and again when it is over at another time than they were told.
func (s *session) limits() {
	if at := s.limit.over(); at.Sub(s.resets).Abs() >= time.Minute {
		s.fine(protocol.UsageLimit)
		s.resets = at
	}
	s.need(protocol.UsageLimit, s.resets)
}

// retry is when a turn is tried again after a usage limit.
func (s *session) retry() time.Time {
	at := time.Now().Round(0).Add(cmp.Or(s.runner.Again, again))
	if over := s.limit.over(); !over.IsZero() && over.Add(after).Before(at) {
		return over.Add(after)
	}
	return at
}

// word gives a text of Claude Code, or nothing when it is something else.
func word(value []byte) (text string) {
	json.Unmarshal(value, &text)
	return text
}
