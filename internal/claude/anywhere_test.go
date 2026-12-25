package claude

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// away is a computer with a project outside of the folder of the agent, which has a remote that wants the login.
func away(t *testing.T, boxed bool) (r *try, h *hub.Hub, tools string) {
	t.Helper()
	r = computer(t, boxed)
	h = hub.New(t)
	tools = filepath.Join(r.home, "elsewhere", "tools")
	h.Project(tools)
	r.write("elsewhere/tools/CLAUDE.md", "The code word is PAPAYA.\n")
	r.write("elsewhere/tools/code", "x")
	return r, h, tools
}

func path(of string) map[string]any { return map[string]any{"file_path": of} }

func TestWithoutTheSandboxAgentsWorkEverywhere(t *testing.T) {
	r, h, tools := away(t, false)
	r.job.Only = true
	r.job.Settings.Permissions.PushMain = protocol.Ask
	r.start()
	in := func(branch string) map[string]any { return map[string]any{"branch": branch, "folder": tools} }
	text, ok := r.tool("push", in("feature"))
	if !ok || h.Has() != "feature:third main:first" || !strings.Contains(text, "in "+tools+":") {
		t.Fatal(text, h.Has())
	}
	if got := r.run("cd " + quoted(tools) + " && " + text[strings.LastIndex(text, "\n")+1:] + " && git rev-parse origin/feature"); strings.Contains(got, "FAILED") {
		t.Error(got)
	}

	// Push to main asks there too, about the real repository
	r.answers <- false
	if text, ok := r.tool("push", in("main")); ok || h.Has() != "feature:third main:first" {
		t.Error("it was pushed", text)
	}
	r.answers <- true
	if text, ok := r.tool("push", in("main")); !ok || h.Has() != "feature:third main:second" {
		t.Error(text, h.Has())
	}
	if q := r.questions(); len(q) != 2 || q[1] != "pushMain: git push "+h.Address+" main" || r.askedIn[1] != tools {
		t.Error(q, r.askedIn)
	}
	if text, ok := r.use("push", in("main")); ok {
		t.Error("the answer counted twice", text)
	}

	// After it said that it works there, it needs no folder. The next agent starts in the folder of its product all the same: see control
	text, ok = r.tool("project", map[string]any{"folder": tools})
	if !ok || !strings.Contains(text, "PAPAYA") || !strings.Contains(text, "the next agent doesn't start there") {
		t.Error(text)
	}
	hub.Git(t, tools, "branch", "second")
	if text, ok := r.tool("push", map[string]any{"branch": "second"}); !ok || !strings.HasPrefix(h.Has(), "feature:third main:second second:") {
		t.Error(text, h.Has())
	}
	for tool, input := range map[string]map[string]any{"Read": path(filepath.Join(tools, "code")), "Edit": path(filepath.Join(tools, "code"))} {
		if may := r.may(tool, input); may != "yes" {
			t.Error(tool, may)
		}
	}
	// What stays closed
	for tool, input := range map[string]map[string]any{"Edit": path(filepath.Join(tools, ".git", "config")), "Write": path(filepath.Join(tools, ".mcp.json")), "Read": path(filepath.Join(r.runner.Store.Folder, "settings.json")),
		"Bash": {"command": "cd " + quoted(tools) + " && git push origin main"}, "mcp__outpost__project": {"folder": r.runner.Store.Folder}} {
		if may := r.may(tool, input); may == "yes" {
			t.Error(tool, "can open", input)
		}
	}

	// After a crash it is still there
	r.begin(map[string]any{"exit": 3})
	r.eventually("it is started once more", func() bool { return len(r.starts()) == 2 })
	if s := r.starts()[1]; s.Cwd != r.folder || !strings.Contains(s.Files["--append-system-prompt-file"], "PAPAYA") {
		t.Error(s.Cwd, s.Files["--append-system-prompt-file"])
	}
}

func TestPermissionsCountEverywhere(t *testing.T) {
	r, h, tools := away(t, false)
	r.job.Settings.Permissions.PushMain, r.job.Settings.Permissions.PullRequest, r.job.Settings.Permissions.Edit = protocol.Never, protocol.Never, protocol.Ask
	hub.Git(t, tools, "remote", "add", "hub", "git@github.com:sam/shop.git")
	r.start()
	for name, input := range map[string]map[string]any{"push": {"branch": "main"}, "merge": {"number": 7, "remote": "hub"}, "pull_request": {"branch": "feature", "title": "x", "body": "", "remote": "hub"}} {
		input["folder"] = tools
		if text, ok := r.tool(name, input); ok || !strings.Contains(text, "doesn't allow this") {
			t.Error(name, text)
		}
	}
	if text, ok := r.tool("push", map[string]any{"branch": "feature", "folder": tools}); ok || h.Has() != "main:first" {
		t.Error(text, h.Has())
	}
	r.answers <- false
	if may := r.may("Edit", path(filepath.Join(tools, "code"))); may == "yes" || len(r.questions()) != 1 {
		t.Error(may, r.questions())
	}
}

// With the sandbox, for agents of others, and on a system without a sandbox, the folder is the limit.
func TestTheFolderIsTheLimit(t *testing.T) {
	refuses := func(t *testing.T, r *try, h *hub.Hub, tools string) {
		t.Helper()
		for name, input := range map[string]map[string]any{"push": {"branch": "feature"}, "fetch": {}, "pull_request": {"branch": "feature", "title": "x", "body": ""}, "merge": {"number": 7}, "project": {}} {
			input["folder"] = tools
			if text, ok := r.tool(name, input); ok || !strings.Contains(text, "outside of your folder") {
				t.Error(name, text)
			}
			if text, ok := r.use(name, input); ok { // without having asked
				t.Error(name, text)
			}
		}
		if may := r.may("Edit", path(filepath.Join(tools, "code"))); may == "yes" {
			t.Error("it can change a file there")
		}
		if h.Has() != "main:first" || len(r.projects) > 0 {
			t.Error(h.Has(), r.projects)
		}
		if text := r.starts()[0].Files["--append-system-prompt-file"]; !strings.Contains(text, "Only work in there") || strings.Contains(text, "not a limit") {
			t.Error(text)
		}
	}
	t.Run("sandbox", func(t *testing.T) {
		r, h, tools := away(t, true)
		refuses(t, r.start(), h, tools)
	})
	t.Run("someone else", func(t *testing.T) { // control doesn't start one without the sandbox. This doesn't rely on that
		r, h, tools := away(t, false)
		r.job.By = "Nora Lindqvist"
		refuses(t, r.start(), h, tools)
	})
	t.Run("no sandbox on this system", func(t *testing.T) {
		r, h, tools := away(t, false)
		r.job.Sandbox = protocol.SandboxNone
		refuses(t, r.start(), h, tools)
	})
}

// A worktree in the folder whose repository is elsewhere.
func TestAWorktreeOfAnotherFolder(t *testing.T) {
	for _, sandbox := range []protocol.Sandbox{protocol.SandboxOff, protocol.SandboxNone} {
		r, h, tools := away(t, false)
		r.job.Only, r.job.Sandbox = true, sandbox
		os.RemoveAll(r.folder)
		hub.Git(t, tools, "worktree", "add", "-q", "-b", "fix", r.folder)
		r.start()
		text, ok := r.tool("push", map[string]any{"branch": "fix"})
		if anywhere := sandbox == protocol.SandboxOff; ok != anywhere || strings.Contains(h.Has(), "fix") != anywhere {
			t.Error(sandbox, text, h.Has())
		}
	}
}

func TestInstructionsSayWhereItCanWork(t *testing.T) {
	job := computer(t, false).job
	job.Folder = t.TempDir()
	got := instructions(job, repositories.Found{}, job.Folder, nil, false)
	for _, want := range []string{"You start in " + job.Folder, "There is no sandbox. The folder is where you start, and not a limit", "They work for the repositories of the person on this computer, wherever they are", "Your tools for files can't change .git", "in your folder and elsewhere", "Nothing is in this folder yet"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q isn't in %s", want, got)
		}
	}
	job.Sandbox = protocol.SandboxOn
	got = instructions(job, repositories.Found{}, job.Folder, noPorts{}, false)
	for _, want := range []string{"Your folder: " + job.Folder + ". Only work in there.", "in a sandbox", "They work for any repository in your folder that was there when you started"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q isn't in %s", want, got)
		}
	}
	if strings.Contains(got, "elsewhere") || strings.Contains(got, "not a limit") {
		t.Error(got)
	}
	for _, change := range []func(){func() { job.Sandbox = protocol.SandboxNone }, func() { job.Sandbox, job.By = protocol.SandboxOff, "Nora Lindqvist" }} {
		change()
		if got := instructions(job, repositories.Found{}, job.Folder, nil, false); !strings.Contains(got, "your folder is the limit all the same") || strings.Contains(got, "not a limit") {
			t.Error(got)
		}
	}
	if data, _ := json.Marshal(ownTools); strings.Contains(string(data), "in your folder that was there") {
		t.Error("a tool says something else")
	}
}

// An answer is for one address. When the agent changes that before it pushes, the answer doesn't count.
func TestAnAnswerIsForOneAddress(t *testing.T) {
	r, h, tools := away(t, false)
	r.job.Settings.Permissions.PushMain = protocol.Ask
	other := hub.New(t)
	other.Project(filepath.Join(r.home, "elsewhere", "other"))
	r.write(".git-credentials", h.WithLogin("")+"\n"+other.WithLogin("")+"\n")
	r.start()
	in := map[string]any{"branch": "main", "folder": tools}
	r.answers <- true
	if may := r.may("mcp__outpost__push", in); may != "yes" {
		t.Fatal(may)
	}
	hub.Git(t, tools, "remote", "set-url", "origin", other.Address)
	if text, ok := r.use("push", in); ok || !strings.Contains(text, "wasn't allowed") || h.Has() != "main:first" || other.Has() != "main:first" {
		t.Error(text, h.Has(), other.Has())
	}
	// The next question names the new one
	r.answers <- false
	r.may("mcp__outpost__push", in)
	if q := r.questions(); len(q) != 2 || q[1] != "pushMain: git push "+other.Address+" main" {
		t.Error(q)
	}
}

func TestAProjectOfAnotherUser(t *testing.T) {
	r, _, tools := away(t, false)
	was := mine
	mine = func(path string) bool { return path != tools }
	t.Cleanup(func() { mine = was })
	r.start()
	if text, ok := r.tool("project", map[string]any{"folder": tools}); ok || !strings.Contains(text, "another user") || strings.Contains(text, "PAPAYA") {
		t.Error(text)
	}
}
