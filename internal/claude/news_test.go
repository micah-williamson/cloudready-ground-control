package claude

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// callsIn is calls, in this message of Claude.
func (r *try) callsIn(message, id, tool string) {
	r.Helper()
	r.says(map[string]any{"type": "assistant", "message": map[string]any{"id": message, "content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": map[string]any{}}}}})
}

// task says something about a command or a subagent, as Claude Code does.
func (r *try) task(what, use string, more map[string]any) {
	r.Helper()
	line := map[string]any{"type": "system", "subtype": "task_" + what, "task_id": "task-" + use, "tool_use_id": use}
	for k, v := range more {
		line[k] = v
	}
	r.says(line)
}

func (r *try) front(use string) {
	r.Helper()
	r.task("started", use, map[string]any{"is_backgrounded": false})
}

// isOver is a command in the background that has ended.
func (r *try) isOver(use string) {
	r.Helper()
	r.task("notification", use, map[string]any{"status": "completed"})
}

// notices are the messages for the next step that it got.
func (r *try) notices() (all []string) {
	r.Helper()
	for _, line := range strings.Split(strings.TrimSpace(r.file("now")), "\n") {
		var got struct {
			Message  struct{ Content string }
			Priority string            `json:"priority"`
			UUID     string            `json:"uuid"`
			Origin   map[string]string `json:"origin"`
		}
		if line == "" || json.Unmarshal([]byte(line), &got, json.MatchCaseInsensitiveNames(true)) != nil || got.Priority != "next" {
			continue
		}
		if got.Message.Content != notice || got.Origin["kind"] != "human" {
			r.Errorf("%+v", got)
		}
		all = append(all, got.UUID)
	}
	return all
}

func (r *try) wantNotices(n int) {
	r.Helper()
	r.eventually(fmt.Sprintf("it is told of %d", n), func() bool { return len(r.notices()) == n })
}

// moved is how often it was asked to move this command to the background.
func (r *try) moved(use string) int {
	return strings.Count(r.file("heard"), fmt.Sprintf(`"subtype":"background_tasks","tool_use_id":%q`, use)) +
		strings.Count(r.file("heard"), fmt.Sprintf(`"tool_use_id":%q,"subtype":"background_tasks"`, use))
}

func (r *try) wantMoved(use string) {
	r.Helper()
	r.eventually(use+" goes on in the background", func() bool { return r.moved(use) == 1 })
}

func (r *try) wokenUp() int { r.host.mu.Lock(); defer r.host.mu.Unlock(); return r.woken }

func (r *try) wantWoken(times int) {
	r.Helper()
	r.eventually(fmt.Sprintf("its listen is to return %d times", times), func() bool { return r.wokenUp() == times })
}

func TestAnyOtherMessage(t *testing.T) {
	r := needing(t)
	r.callsIn("m1", "b1", "Bash")
	r.front("b1")
	r.sent <- struct{}{}
	r.wantNotices(1)
	r.wantMoved("b1")
	r.sent <- struct{}{} // only once until it listens
	fake.Never(t, "it is told again, or interrupted", func() bool { return len(r.notices()) > 1 || r.interrupted() > 0 })

	// What it begins before it listens doesn't keep it from that
	r.gets("b1", "Command was moved to the background")
	r.callsIn("m2", "b2", "Bash")
	r.front("b2")
	r.wantMoved("b2")

	r.callsIn("m3", "l1", listen)
	r.sent <- struct{}{}
	fake.Never(t, "it is told while it listens", func() bool { return len(r.notices()) > 1 })
	r.gets("l1", "<message>Use the other branch</message>")
	r.callsIn("m4", "b3", "Bash")
	r.front("b3")
	fake.Never(t, "a command is moved for nothing", func() bool { return r.moved("b3") > 0 })
	r.sent <- struct{}{}
	r.wantNotices(2)
	r.wantMoved("b3")
	if all := r.notices(); all[0] == all[1] {
		t.Error("the same uuid twice")
	}
}

func TestCommandsOfSubagentsStay(t *testing.T) {
	r := needing(t)
	r.callsIn("m1", "a1", "Agent")
	r.front("a1")
	r.task("started", "c1", map[string]any{"is_backgrounded": false, "owned_by_subagent": true})
	r.sent <- struct{}{}
	r.wantMoved("a1") // the subagent itself is what the agent waits for
	r.task("notification", "c1", map[string]any{"owned_by_subagent": true})
	r.gets("a1", "Moved to the background")
	r.callsIn("m2", "l1", listen)
	fake.Never(t, "what a subagent runs changes something", func() bool { return r.moved("c1") > 0 || r.wokenUp() > 0 })
}

// The notice would come together with the message, and have it listen again in the middle of its work.
func TestAMessageThatItGetsByItself(t *testing.T) {
	r := needing(t)
	r.saysText(nil)
	r.sent <- struct{}{}
	r.wantNotices(1)
	r.calls("l1", listen)
	id := r.notices()[0]
	r.eventually("the notice is taken back", func() bool {
		heard := r.file("heard")
		return strings.Contains(heard, `"cancel_async_message"`) && strings.Contains(heard, fmt.Sprintf(`"message_uuid":%q`, id))
	})
}

// Claude Code runs one tool after another, so this listen begins once the command is over or moved.
func TestAListenBehindACommand(t *testing.T) {
	for what, begin := range map[string]func(*try){
		"any message": func(r *try) { r.sent <- struct{}{} }, "one to read now": func(r *try) { r.now <- struct{}{} },
	} {
		t.Run(what, func(t *testing.T) {
			r := needing(t)
			r.callsIn("m1", "b1", "Bash")
			r.callsIn("m1", "l1", listen)
			r.may("Read", map[string]any{"file_path": r.folder + "/README.md"}) // the answer comes after all of that was read
			begin(r)
			r.front("b1")
			r.wantMoved("b1")
			if r.interrupted() > 0 || len(r.notices()) > 0 {
				t.Error("it is told as well, and listens already")
			}
		})
	}
}

func TestACommandBehindAListen(t *testing.T) {
	r := needing(t)
	r.callsIn("m1", "l1", listen)
	r.callsIn("m1", "b1", "Bash")
	r.gets("l1", "<message>Hello</message>")
	r.front("b1")
	r.wantMoved("b1") // Claude reads the message only after it
}

// The notice begins the next turn by itself.
func TestATurnThatEndsBeforeTheNotice(t *testing.T) {
	r := needing(t)
	r.saysText(nil)
	r.sent <- struct{}{}
	r.wantNotices(1)
	r.ended(nil)
	fake.Never(t, "it is told to listen as well", func() bool { return r.told("Call listen again.") > 0 })
	r.says(map[string]any{"type": "command_lifecycle", "command_uuid": r.notices()[0], "state": "started"})
	r.saysText(nil)
	r.ended(nil) // it had the notice, and didn't listen
	r.eventually("it is told to listen", func() bool { return r.told("Call listen again.") == 1 })
}

func TestAnyOtherMessageWhileThePersonChooses(t *testing.T) {
	r := needing(t)
	step := r.flag()
	r.wantNeeds("+safeguard")
	r.sent <- struct{}{}
	fake.Never(t, "it is told while the person chooses", func() bool { return len(r.notices()) > 0 })
	r.choices <- protocol.SwitchModel
	r.chose(step)
	r.saysText(nil)
	r.eventually("it is told after that", func() bool {
		if len(r.notices()) == 0 {
			r.saysText(nil) // the choice can be on its way still
		}
		return len(r.notices()) == 1
	})
}

func TestSomethingInTheBackgroundIsOver(t *testing.T) {
	r := needing(t)
	r.callsIn("m1", "l1", listen)
	r.isOver("b1")
	r.wantWoken(1)
	r.isOver("b2")
	fake.Never(t, "it is woken twice", func() bool { return r.wokenUp() > 1 })
	r.reconnect() // that can have got lost
	r.wantWoken(2)

	// It heard of both with the result, so the next listen stays
	r.gets("l1", "Something is over")
	r.callsIn("m2", "l2", listen)
	fake.Never(t, "it is woken for nothing", func() bool { return r.wokenUp() > 2 })
	r.gets("l2", "<message>Hello</message>")

	// It heard of this one with the result of a command
	r.callsIn("m3", "b3", "Bash")
	r.isOver("b4")
	r.gets("b3", "done")
	r.callsIn("m4", "l3", listen)
	fake.Never(t, "it is woken for what it knows", func() bool { return r.wokenUp() > 2 })
	r.gets("l3", "<message>Hello</message>")

	// This one ended after Claude began to write that it listens
	r.callsIn("m5", "t1", "Read")
	r.gets("t1", "text")
	r.isOver("b5")
	r.says(map[string]any{"type": "assistant", "message": map[string]any{"id": "m5", "content": []any{}}})
	r.callsIn("m5", "l4", listen)
	r.wantWoken(3)
}

// The result of a command that it waited for says that it is over.
func TestACommandInTheForegroundIsOver(t *testing.T) {
	r := needing(t)
	r.callsIn("m1", "b1", "Bash")
	r.front("b1")
	r.isOver("b1")
	r.callsIn("m1", "l1", listen)
	r.gets("b1", "done")
	fake.Never(t, "its listen is to return", func() bool { return r.wokenUp() > 0 })
}

func TestWakingOnlyAListenThatHasBegun(t *testing.T) {
	r := needing(t)
	r.callsIn("m1", "b1", "Bash")
	r.callsIn("m1", "l1", listen)
	r.isOver("b2")
	fake.Never(t, "a listen behind a command is to return", func() bool { return r.wokenUp() > 0 })
	r.gets("b1", "done")
	r.wantWoken(1)
}

// Its result never comes.
func TestAToolOfATurnThatWasEnded(t *testing.T) {
	r := needing(t)
	r.callsIn("m1", "b1", "Bash")
	r.now <- struct{}{}
	r.wantInterrupted(1)
	r.ended(map[string]any{"terminal_reason": "aborted_tools"})
	r.callsIn("m2", "l1", listen)
	r.isOver("b1")
	r.wantWoken(1)
}

func TestAListenThatReturnsSoonForThis(t *testing.T) {
	r := needing(t)
	for i := range 5 { // it is no try to get back into its chat, however often
		id := fmt.Sprint("l", i)
		r.callsIn(id, id, listen)
		r.isOver("b" + id)
		r.wantWoken(i + 1)
		r.gets(id, "Something is over")
		r.ended(nil)
		r.eventually("it is told to listen", func() bool { return r.told("Call listen again.") == i+1 })
	}
	if r.keys > 0 {
		t.Error("it got a new key")
	}
}
