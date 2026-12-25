package claude

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// again starts it once more with other settings, in the session of before.
func (r *try) again() {
	r.Helper()
	r.stop()
	r.ends()
	r.mu.Lock()
	r.running = 0
	r.mu.Unlock()
	r.job.Resume, r.job.Address = "session-7", r.base+"/mcp/SECONDKEY"
	r.start()
}

func TestStartedAgainWithOtherSettings(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.job.Settings.Permissions.Deploy = protocol.Allow
		r.start()
		mark := "7" + time.Now().Format("150405.000000")
		if runtime.GOOS == "linux" {
			r.run("(setsid sleep " + mark + " >/dev/null 2>&1 &); sleep 0.2")
		}
		if said := r.may("Bash", map[string]any{"command": "npm publish"}); said != "yes" {
			t.Error(said)
		}
		before := r.file("heard")
		r.job.Settings.Permissions.Deploy = protocol.Never
		r.again()
		if out, err := exec.Command("ps", "-axo", "args=").Output(); err == nil && strings.Contains(string(out), "sleep "+mark) {
			t.Error("a command of before goes on")
		}
		s := r.starts()[1]
		if !strings.Contains(strings.Join(s.Args, " "), "--resume session-7") || !strings.Contains(s.Files["--mcp-config"], "SECONDKEY") {
			t.Errorf("%+v", s)
		}
		// Claude Code goes by the instructions that the session began with, so the new ones are said.
		r.eventually("it is told", func() bool {
			return strings.Contains(r.file("heard"), "Outpost started you again, because the person changed")
		})
		told := strings.TrimPrefix(r.file("heard"), before)
		for _, want := range []string{"All of your commands that ran were stopped", "Then call listen again", `- Deploy or publish: no\n`} {
			if !strings.Contains(told, want) {
				t.Errorf("%q isn't in %s", want, told)
			}
		}
		if strings.Contains(told, "TANGERINE") {
			t.Error("the instructions of its project are said once more")
		}
		if said := r.may("Bash", map[string]any{"command": "npm publish"}); !strings.HasPrefix(said, "no") {
			t.Error(said)
		}

		// One crash is as good as ever, and then it hears only that.
		r.begin(map[string]any{"exit": 3})
		r.eventually("it is started once more", func() bool {
			return len(r.starts()) == 3 && strings.Contains(r.file("heard"), "You were started again")
		})
		if s := r.starts()[2]; !strings.Contains(strings.Join(s.Args, " "), "--resume session-7") {
			t.Errorf("%+v", s)
		}
		if strings.Count(r.file("heard"), "Outpost started you again") != 1 {
			t.Error("it hears about the settings again")
		}
	})
}

// Such as when Claude Code doesn't keep its sessions. Then it hears the chat anew from CloudReady, as each new one does.
func TestTheSessionIsGone(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.write(".claude/forgot/session-7", "")
	r.again()
	s := r.starts()
	if len(s) != 3 || strings.Contains(strings.Join(s[2].Args, " "), "--resume") || !strings.Contains(s[2].Files["--mcp-config"], "NEWKEY1") {
		t.Fatalf("%+v", s)
	}
	if !strings.Contains(r.logged(), "No conversation found") {
		t.Error(r.logged())
	}
	r.begin(map[string]any{"exit": 3}) // that was no crash, so there can be one
	r.eventually("it is started once more", func() bool { return len(r.starts()) == 4 })
	r.begin(map[string]any{"exit": 3})
	if err := r.ends(); reason(t, err) != protocol.Crashed {
		t.Error(err)
	}
}
