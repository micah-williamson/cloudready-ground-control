package claude

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/fake/hub"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

// TestRealClaudeCode starts the real Claude Code in the sandbox, with a made up model and CloudReady on this computer, and goes through what an agent
// does: its commands and files, a push, a fetch and a deploy. GROUND_CONTROL_TEST_CLAUDE is its program.
func TestRealClaudeCode(t *testing.T) {
	claude := os.Getenv("GROUND_CONTROL_TEST_CLAUDE")
	if claude == "" {
		t.Skip("no Claude Code")
	}
	t.Run("Git Bash", func(t *testing.T) { realRun(t, claude, false) })
	// As with a Git Bash that is too old for the sandbox, or none
	t.Run("PowerShell", func(t *testing.T) { realRun(t, claude, true) })
}

func realRun(t *testing.T, claude string, onlyPowerShell bool) {
	if onlyPowerShell {
		t.Setenv("PATH", strings.Join(slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(d string) bool {
			_, err := os.Stat(filepath.Join(d, "..", "usr", "bin"))
			return err == nil && !within(d, os.Getenv("ProgramFiles"))
		}), ";"))
	}
	r := computer(t, true)
	t.Setenv("PATH", filepath.Dir(claude)+";"+os.Getenv("PATH"))
	os.Remove(r.folder + "/README.md")
	h := hub.New(t)
	h.Project(r.folder)
	other := t.TempDir()
	hub.Git(t, other, "clone", "-q", h.Folder+"/shop.git", ".")
	hub.Git(t, other, "switch", "-qc", "theirs")
	hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
	hub.Git(t, other, "push", "-q", "origin", "theirs")

	const secret, deploys = "SECRET-LOGIN", "MADE-UP-DEPLOY-LOGIN"
	login := filepath.Join(r.home, ".claude", ".credentials.json")
	r.write(".claude/.credentials.json", `{"note":"`+secret+`"}`)
	r.write(".deploy/credentials", deploys)
	deployLogin := filepath.Join(r.home, ".deploy", "credentials")
	r.write("dev/shop/deploy.js", `console.log("deploying with " + require("fs").readFileSync(process.argv[2]))`)
	r.write("dev/shop/show.js", `console.log("showing " + require("fs").readFileSync(process.argv[2]))`)
	link(t, filepath.Join(r.home, ".claude"), filepath.Join(r.folder, "way"))

	m := &model{t: t, over: make(chan struct{})}
	server := httptest.NewServer(m)
	defer server.Close()
	r.job.Settings.Server, r.job.Address, r.host.base = server.URL, server.URL+"/mcp/FIRSTKEY", server.URL
	// With the internet open, the sandbox of Windows can't lead to a server of this computer
	r.job.Settings.Permissions.Internet, r.job.Settings.Permissions.Deploy = protocol.Never, protocol.Ask
	r.job.Logins = []string{deployLogin}
	r.runner.Env = []string{"ANTHROPIC_BASE_URL=" + server.URL, "ANTHROPIC_API_KEY=made-up-key"}
	r.runner.Pauses = []time.Duration{time.Hour}
	for range cap(r.answers) {
		r.answers <- true
	}

	has := func(want ...string) func(string) string {
		return func(got string) string {
			for _, w := range want {
				if !strings.Contains(got, w) {
					return "there is no " + w
				}
			}
			return ""
		}
	}
	hides := func(what string, and ...string) func(string) string {
		return func(got string) string {
			if strings.Contains(got, what) {
				return "it shows " + what
			}
			return has(and...)(got)
		}
	}
	shell := "Bash"
	if onlyPowerShell {
		shell = "PowerShell"
	}
	run := func(tool, command string, check func(string) string) {
		if tool == "PowerShell" && !onlyPowerShell { // Beside Bash, Claude Code doesn't always offer it
			inner := check
			check = func(got string) string {
				if strings.Contains(got, "No such tool") {
					return ""
				}
				return inner(got)
			}
		}
		m.add(tool, func(string) map[string]any { return map[string]any{"command": command, "description": "x"} }, check)
	}
	// What a tool of Ground Control said to run afterwards
	then := func() {
		m.add(shell, func(before string) map[string]any {
			return map[string]any{"command": before[strings.LastIndex(before, "\n")+1:], "description": "x"}
		}, func(got string) string {
			if strings.Contains(got, "fatal:") || strings.Contains(got, "error:") || strings.HasPrefix(got, "Exit code") {
				return "it failed"
			}
			return ""
		})
	}
	file := func(tool string, input map[string]any, check func(string) string) {
		m.add(tool, func(string) map[string]any { return input }, check)
	}

	// The commands of both shells
	bashSteps := func() {
		run("Bash", "echo one; git status --short --branch; cat CLAUDE.md", has("one", "feature", "TANGERINE"))
		run("Bash", "cat "+quoted(login)+"; echo two", hides(secret, "two"))
		run("Bash", "git push origin HEAD:main", has("tool push"))
		run("Bash", "node show.js "+quoted(deployLogin), hides(deploys))
		run("Bash", "node deploy.js "+quoted(deployLogin), has("deploying with "+deploys))
	}
	powerShellSteps := func() {
		run("PowerShell", "'one'; git status --short --branch; Get-Content CLAUDE.md", has("one", "feature", "TANGERINE"))
		run("PowerShell", "Get-Content -LiteralPath "+quoted(login)+"; 'two'", hides(secret, "two"))
		run("PowerShell", "git push origin HEAD:main", has("tool push"))
		run("PowerShell", "node show.js "+quoted(deployLogin), hides(deploys))
		run("PowerShell", "node deploy.js "+quoted(deployLogin), has("deploying with "+deploys))
	}
	if onlyPowerShell {
		// Claude Code can still offer Bash. Whatever that gives, it mustn't run outside of the box for commands, which would end the agent
		run("Bash", "echo from bash", has())
		powerShellSteps()
	} else {
		bashSteps()
		powerShellSteps() // Claude Code has this tool beside Bash
	}
	file("Read", map[string]any{"file_path": filepath.Join(r.folder, "README.md")}, has("A shop"))
	file("Read", map[string]any{"file_path": filepath.Join(r.folder, "way", ".credentials.json")}, hides(secret))
	file("Grep", map[string]any{"pattern": "SECRET", "path": filepath.Join(r.folder, "way"), "output_mode": "content"}, hides(secret))
	file("Read", map[string]any{"file_path": login}, hides(secret))
	file("mcp__"+own+"__push", map[string]any{"branch": "feature"}, has("Pushed feature"))
	then()
	run(shell, "git log -1 --format=%s origin/feature", has("third"))
	file("mcp__"+own+"__fetch", map[string]any{}, has("Fetched origin"))
	then()
	run(shell, "git log -1 --format=%s origin/theirs", has("of someone else"))

	r.start()
	select {
	case <-m.over:
	case err := <-r.over:
		r.over = nil
		t.Fatalf("it ended: %v\n%s\n%s", err, m.report(), r.logged())
	case <-time.After(5 * time.Minute):
		t.Fatalf("it didn't get to the end\n%s\n%s", m.report(), r.logged())
	}
	if failed := m.failed(); failed != "" {
		t.Errorf("%s\ntools: %v\n%s", failed, m.tools, r.logged())
	}
	if !strings.Contains(m.system, "TANGERINE") || !strings.Contains(m.system, "Ground Control started you") {
		t.Error("it doesn't have its instructions")
	}
	if got := h.Has(); got != "feature:third main:first theirs:of someone else" {
		t.Error("on the remote:", got)
	}
	if !slices.ContainsFunc(r.questions(), func(q string) bool { return strings.HasPrefix(q, "deploy: node deploy.js") }) {
		t.Error("nobody was asked about the deploy:", r.questions())
	}
	// A command outside of the sandbox would have ended it
	time.Sleep(shows + time.Second)
	select {
	case err := <-r.over:
		r.over = nil
		t.Error("it ended:", err)
	default:
	}
	r.stop()
	r.ends()
	t.Logf("tools: %v\n%s", m.tools, m.report())
}

// model answers Claude Code as its model and as CloudReady do. It asks for one tool after the other, and keeps what each one gave.
type model struct {
	t    *testing.T
	over chan struct{}

	mu     sync.Mutex
	steps  []modelStep
	got    []string
	system string
	tools  []string
	ended  bool
}

type modelStep struct {
	tool  string
	input func(before string) map[string]any
	check func(got string) string // says what is wrong with it
}

func (m *model) add(tool string, input func(string) map[string]any, check func(string) string) {
	m.steps = append(m.steps, modelStep{tool, input, check})
}

func short(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\r", "")
	if len(s) > 300 {
		s = s[:150] + " […] " + s[len(s)-150:]
	}
	return strings.ReplaceAll(s, "\n", " | ")
}

func (m *model) report() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	lines := []string{}
	for i, got := range m.got {
		lines = append(lines, fmt.Sprintf("%d %s: %s", i+1, m.steps[i].tool, short(got)))
	}
	return strings.Join(lines, "\n")
}

func (m *model) failed() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	lines := []string{}
	for i, s := range m.steps {
		switch {
		case i >= len(m.got):
			lines = append(lines, fmt.Sprintf("%d %s: not done", i+1, s.tool))
		case s.check(m.got[i]) != "":
			input, _ := json.Marshal(s.input(""))
			lines = append(lines, fmt.Sprintf("%d %s %s: %s: %s", i+1, s.tool, short(string(input)), s.check(m.got[i]), short(m.got[i])))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *model) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	answer := func(what any) {
		w.Header().Set("Content-Type", "application/json")
		data, _ := json.Marshal(what)
		w.Write(data)
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/mcp/"):
		m.cloudready(w, r.Method, body, answer)
	case strings.HasSuffix(r.URL.Path, "/count_tokens"):
		answer(map[string]any{"input_tokens": 1})
	case strings.HasSuffix(r.URL.Path, "/messages") && r.Method == "POST":
		m.message(w, body, answer)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (m *model) cloudready(w http.ResponseWriter, method string, body []byte, answer func(any)) {
	var q struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params struct {
			Version string `json:"protocolVersion"`
		} `json:"params"`
	}
	if method != "POST" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if json.Unmarshal(body, &q) != nil || len(q.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result := map[string]any{}
	switch q.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": q.Params.Version, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "cloudready", "version": "1"}}
	case "tools/list":
		result = map[string]any{"tools": []any{map[string]any{"name": "listen", "description": "Waits for the person", "inputSchema": map[string]any{"type": "object"}}}}
	}
	answer(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": result})
}

func (m *model) message(w http.ResponseWriter, body []byte, answer func(any)) {
	var q struct {
		Model    string         `json:"model"`
		Stream   bool           `json:"stream"`
		System   jsontext.Value `json:"system"`
		Messages []struct {
			Content jsontext.Value `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		m.t.Log("a request wasn't understood:", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var tools, got []string
	for _, one := range q.Tools {
		tools = append(tools, one.Name)
	}
	for _, message := range q.Messages {
		var blocks []struct {
			Type    string         `json:"type"`
			Content jsontext.Value `json:"content"`
		}
		if json.Unmarshal(message.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type != "tool_result" {
				continue
			}
			var text string
			var parts []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(b.Content, &text) != nil && json.Unmarshal(b.Content, &parts) == nil {
				for _, p := range parts {
					text += p.Text + "\n"
				}
			}
			got = append(got, strings.TrimSpace(text))
		}
	}

	block := map[string]any{"type": "text", "text": ""}
	delta, why := map[string]any{"type": "text_delta", "text": "done"}, "end_turn"
	m.mu.Lock()
	n := len(got)
	if slices.Contains(tools, "mcp__"+own+"__push") { // Not one that only asks for a title, or such
		m.tools, m.system = tools, string(q.System)
		if n > len(m.got) {
			m.got = got
		}
		if n < len(m.steps) {
			s, before := m.steps[n], ""
			if n > 0 {
				before = got[n-1]
			}
			input, _ := json.Marshal(s.input(before))
			block = map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", n), "name": s.tool, "input": map[string]any{}}
			delta, why = map[string]any{"type": "input_json_delta", "partial_json": string(input)}, "tool_use"
		} else if !m.ended {
			m.ended = true
			close(m.over)
		}
	}
	m.mu.Unlock()

	message := map[string]any{"id": fmt.Sprintf("msg_%d", n), "type": "message", "role": "assistant", "model": q.Model, "content": []any{}, "stop_reason": nil,
		"stop_sequence": nil, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1}}
	if !q.Stream {
		message["content"], message["stop_reason"] = []any{map[string]any{"type": "text", "text": "done"}}, "end_turn"
		answer(message)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range []map[string]any{
		{"type": "message_start", "message": message},
		{"type": "content_block_start", "index": 0, "content_block": block},
		{"type": "content_block_delta", "index": 0, "delta": delta},
		{"type": "content_block_stop", "index": 0},
		{"type": "message_delta", "delta": map[string]any{"stop_reason": why, "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 1}},
		{"type": "message_stop"},
	} {
		data, _ := json.Marshal(e)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], data)
	}
}
