package claude

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/agents"
	"github.com/micah-williamson/cloudready-ground-control/internal/fake"
	"github.com/micah-williamson/cloudready-ground-control/internal/fake/hub"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

// The variables are those of the tests of the sandbox: GROUND_CONTROL_TEST_TOOLS has a pasta that isn't installed, and with
// GROUND_CONTROL_TEST_REQUIRE=1 nothing is left out. GROUND_CONTROL_TEST_SELF is a build of testdata/self to use, such as one that has an
// AppArmor profile.
var self, pretend string

func TestMain(m *testing.M) {
	if tools := os.Getenv("GROUND_CONTROL_TEST_TOOLS"); tools != "" {
		os.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	}
	if fake.InWorld() { // see TestAnAgentShowsAPage
		dir := os.Getenv("GROUND_CONTROL_TEST_BUILT")
		self, pretend = os.Getenv("GROUND_CONTROL_TEST_SELF"), filepath.Join(dir, "claude")
		os.Exit(fake.Live(m.Run))
	}
	dir, err := os.MkdirTemp("", "gc-claude-")
	if err != nil {
		panic(err)
	}
	ending := ""
	if runtime.GOOS == "windows" {
		ending = ".exe"
	}
	self, pretend = filepath.Join(dir, "self"+ending), filepath.Join(dir, "claude"+ending)
	for to, from := range map[string]string{self: "./testdata/self", pretend: "./testdata/claude"} {
		build := exec.Command("go", "build", "-o", to, from)
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			panic(string(out))
		}
	}
	if p := os.Getenv("GROUND_CONTROL_TEST_SELF"); p != "" {
		self = p
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// host is Ground Control for one agent.
type host struct {
	mu       sync.Mutex
	running  int
	keys     int
	asked    []string
	log      []string
	working  []bool
	back     chan struct{}
	answers  chan bool
	withdrew int
	page     func() error
	refused  []string
}

func (h *host) Running()               { h.mu.Lock(); defer h.mu.Unlock(); h.running++ }
func (h *host) Working(is bool)        { h.mu.Lock(); defer h.mu.Unlock(); h.working = append(h.working, is) }
func (h *host) Page(open func() error) { h.mu.Lock(); defer h.mu.Unlock(); h.page = open }
func (h *host) Refused(name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refused = append(h.refused, name)
}
func (h *host) Log(f string, v ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log = append(h.log, fmt.Sprintf(f, v...))
}

func (h *host) Ask(ctx context.Context, of protocol.Asked, exact, folder string) (bool, error) {
	if len(exact) > protocol.MaxExact {
		return false, agents.ErrTooLong
	}
	h.mu.Lock()
	h.asked = append(h.asked, string(of)+": "+exact)
	h.mu.Unlock()
	select {
	case yes := <-h.answers:
		return yes, nil
	case <-ctx.Done():
		h.mu.Lock()
		defer h.mu.Unlock()
		h.withdrew++
		return false, ctx.Err()
	}
}

func (h *host) NewKey(context.Context) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.keys++
	return fmt.Sprintf("http://127.0.0.1:9/mcp/NEWKEY%d", h.keys), nil
}

func (h *host) Reconnected() <-chan struct{} { h.mu.Lock(); defer h.mu.Unlock(); return h.back }

func (h *host) reconnect() {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.back)
	h.back = make(chan struct{})
}

func (h *host) questions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.asked...)
}
func (h *host) logged() string { h.mu.Lock(); defer h.mu.Unlock(); return strings.Join(h.log, "\n") }

// try is a computer with a home folder of its own, and one agent.
type try struct {
	*testing.T
	*host
	home, folder string
	job          agents.Job
	runner       *Runner
	stop         context.CancelFunc
	over         chan error
	steps        int
}

func leaveOut(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("GROUND_CONTROL_TEST_REQUIRE") != "" {
		t.Fatal(why)
	}
	t.Skip(why)
}

// computer has the login and the program in it, and nothing runs yet. With `boxed`, the agent is in the sandbox.
func computer(t *testing.T, boxed bool) *try {
	t.Helper()
	if boxed {
		if runtime.GOOS != "linux" {
			t.Skip("the sandbox was only tried on Linux")
		}
		if p := sandbox.Problems(t.Context()); len(p) > 0 {
			leaveOut(t, fmt.Sprint(p))
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/.config")
	store := settings.Store{Folder: filepath.Join(home, ".config", "ground-control")}
	t.Setenv("GROUND_CONTROL_HOME", store.Folder)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "of another one")
	r := &try{T: t, host: &host{back: make(chan struct{}), answers: make(chan bool, 10)}, home: home, folder: filepath.Join(home, "dev", "shop"),
		runner: &Runner{Store: store, Self: self, Pauses: slices.Repeat([]time.Duration{10 * time.Millisecond}, 4)}}
	r.write(".claude/.credentials.json", "SECRET-LOGIN")
	r.write(".claude/settings.json", "{}")
	r.write(".claude.json", "{}")
	r.write(".ssh/id", "SECRET")
	r.write("dev/other/code", "SECRET")
	r.write("dev/shop/README.md", "A shop\n")
	r.write("dev/shop/CLAUDE.md", "The code word is TANGERINE.\n")
	if _, err := store.Change(func(*settings.Settings) error { return nil }); err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(pretend)
	if err != nil {
		t.Fatal(err)
	}
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	r.write("bin/"+name, string(program))
	os.Chmod(home+"/bin/"+name, 0o755)
	t.Setenv("PATH", filepath.Join(home, "bin")+string(filepath.ListSeparator)+os.Getenv("PATH"))
	r.job = agents.Job{Start: "start_1", Chat: "chat_1", Product: "Shop", Address: "http://127.0.0.1:9/mcp/FIRSTKEY", Folders: []string{r.folder}, Settings: settings.Defaults(),
		Sandbox: protocol.SandboxOff}
	if boxed {
		r.job.Sandbox = protocol.SandboxOn
	}
	return r
}

func (r *try) write(path, text string) {
	r.Helper()
	path = filepath.Join(r.home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.Fatal(err)
	}
}

func (r *try) start() *try {
	r.Helper()
	ctx, stop := context.WithCancel(r.Context())
	r.stop, r.over = stop, make(chan error, 1)
	go func() { r.over <- r.runner.Run(ctx, r.job, r.host) }()
	r.Cleanup(func() {
		stop()
		if r.over != nil {
			<-r.over
		}
	})
	r.eventually("it runs", func() bool {
		select {
		case err := <-r.over:
			r.over = nil
			r.Fatalf("it ended: %v", err)
		default:
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.running > 0
	})
	return r
}

// ends waits for the end, and gives what Run said.
func (r *try) ends() error {
	r.Helper()
	select {
	case err := <-r.over:
		r.over = nil
		return err
	case <-time.After(20 * time.Second):
		r.Fatalf("it didn't end. %s", r.logged())
		return nil
	}
}

func (r *try) eventually(what string, is func() bool) {
	r.Helper()
	for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.Fatalf("never happened: %s. %s", what, r.logged())
		}
	}
}

func (r *try) file(name string) string {
	data, _ := os.ReadFile(filepath.Join(r.folder, name))
	return string(data)
}

// begin gives the pretended Claude Code something to do.
func (r *try) begin(step map[string]any) (name string) {
	r.Helper()
	r.steps++
	name = fmt.Sprintf("step%d", r.steps)
	data, err := json.Marshal(step)
	if err != nil {
		r.Fatal(err)
	}
	r.write("dev/shop/do/."+name, string(data))
	if err := os.Rename(filepath.Join(r.folder, "do", "."+name), filepath.Join(r.folder, "do", name)); err != nil {
		r.Fatal(err)
	}
	return name
}

func (r *try) result(name string) (text string) {
	r.Helper()
	r.eventually("the end of "+name, func() bool {
		data, err := os.ReadFile(filepath.Join(r.folder, "done", name))
		text = string(data)
		return err == nil
	})
	return text
}

func (r *try) do(step map[string]any) string { r.Helper(); return r.result(r.begin(step)) }

func (r *try) says(line map[string]any) { r.Helper(); r.do(map[string]any{"line": line}) }

func wants(tool string, input map[string]any) map[string]any {
	return map[string]any{"request": map[string]any{"subtype": "can_use_tool", "tool_name": tool, "input": input, "tool_use_id": "toolu_" + tool}}
}

type answered struct {
	Response struct {
		Subtype  string `json:"subtype"`
		Response struct {
			Behavior string         `json:"behavior"`
			Message  string         `json:"message"`
			Input    jsontext.Value `json:"updatedInput"`
			MCP      struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
					Tools []struct {
						Name string `json:"name"`
					} `json:"tools"`
				} `json:"result"`
			} `json:"mcp_response"`
		} `json:"response"`
	} `json:"response"`
}

func (r *try) read(text string) (a answered) {
	r.Helper()
	if err := json.Unmarshal([]byte(text), &a); err != nil {
		r.Fatalf("%s: %v", text, err)
	}
	return a
}

// may says "yes", or "no: why".
func (r *try) may(tool string, input map[string]any) string {
	r.Helper()
	a := r.read(r.do(wants(tool, input))).Response.Response
	switch a.Behavior {
	case "allow":
		return "yes"
	case "deny":
		return "no: " + a.Message
	}
	r.Fatalf("%+v", a)
	return ""
}

func (r *try) run(command string) string { r.Helper(); return r.do(map[string]any{"run": command}) }

// tool asks for a tool of Ground Control and then uses it, as Claude Code does.
func (r *try) tool(name string, input map[string]any) (string, bool) {
	r.Helper()
	if may := r.may("mcp__ground-control__"+name, input); may != "yes" {
		return may, false
	}
	return r.use(name, input)
}

func (r *try) use(name string, input map[string]any) (string, bool) {
	r.Helper()
	result := r.read(r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": own,
		"message": map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": name, "arguments": input}}}})).Response.Response.MCP.Result
	if len(result.Content) != 1 {
		r.Fatalf("%+v", result)
	}
	return result.Content[0].Text, !result.IsError
}

type started struct {
	Args  []string          `json:"args"`
	Env   []string          `json:"env"`
	Files map[string]string `json:"files"`
	Cwd   string            `json:"cwd"`
}

func (r *try) starts() (all []started) {
	r.Helper()
	for line := range strings.Lines(r.file("started")) {
		var s started
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			r.Fatal(err)
		}
		all = append(all, s)
	}
	return all
}

func reason(t *testing.T, err error) protocol.Reason {
	t.Helper()
	var f *agents.Failure
	if !errors.As(err, &f) {
		t.Fatalf("no reason: %v", err)
	}
	return f.Reason
}

// both runs a test without the sandbox and in it.
func both(t *testing.T, test func(*testing.T, bool)) {
	t.Run("without the sandbox", func(t *testing.T) { test(t, false) })
	t.Run("in the sandbox", func(t *testing.T) { test(t, true) })
}

func TestHowItStarts(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		s := r.starts()[0]
		args, env := strings.Join(s.Args, " "), strings.Join(s.Env, "\n")
		if strings.Contains(args+env, "FIRSTKEY") {
			t.Error("the key is where others can see it")
		}
		if !strings.Contains(s.Files["--mcp-config"], "FIRSTKEY") || !strings.Contains(s.Files["--mcp-config"], `"timeout":3600000`) {
			t.Error(s.Files["--mcp-config"])
		}
		for _, want := range []string{"--setting-sources= ", "--permission-prompt-tool stdio", "--permission-mode manual", "--strict-mcp-config", "--effort low", "thinking-agent"} {
			if !strings.Contains(args, want) {
				t.Errorf("%q isn't in %s", want, args)
			}
		}
		if strings.Contains(args, "bypass") || strings.Contains(args, "dangerously") || strings.Contains(args, "--restricted") != boxed {
			t.Error(args)
		}
		if strings.Contains(env, "of another one") {
			t.Error("it has variables of another agent")
		}
		if s.Cwd != r.folder || !strings.Contains(s.Files["--append-system-prompt-file"], "TANGERINE") {
			t.Error(s.Cwd, s.Files["--append-system-prompt-file"])
		}
		if !strings.Contains(r.file("heard"), first) {
			t.Error(r.file("heard"))
		}
		r.stop()
		r.ends()
		if _, err := os.Stat(r.runner.folder()); err == nil {
			t.Error("its files stayed")
		}
	})
}

func TestTheSettingsOfClaudeCode(t *testing.T) {
	job := agents.Job{Folders: []string{"/home/sam/dev/shop", "/home/sam/a(b)"}, Settings: settings.Defaults(), Sandbox: protocol.SandboxOn}
	s := settingsFor(job)
	if len(s.Permissions.Allow) != 3 || s.Permissions.Allow[0] != "Edit(//home/sam/dev/shop/**)" || !s.DisableAllHooks || !s.Permissions.BlockReads {
		t.Errorf("%+v", s)
	}
	job.Settings.Permissions.Edit, job.Settings.Permissions.Internet = protocol.Ask, protocol.Never
	s = settingsFor(job)
	if len(s.Permissions.Allow) != 0 || !strings.Contains(strings.Join(s.Permissions.Deny, " "), "WebFetch") || strings.Contains(tools(job), "Web") {
		t.Errorf("%+v", s)
	}
	job.Settings.Permissions.Edit = protocol.Never
	if strings.Contains(tools(job), "Read") || strings.Contains(tools(job), "Edit") {
		t.Error(tools(job))
	}
	job.Settings.Permissions.Internet = protocol.Listed
	if !internet(job) || !strings.Contains(tools(job), "WebFetch") {
		t.Error("with a list, the filter decides, and not Claude Code")
	}
}

func TestPermissions(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		command := func(c string) string {
			t.Helper()
			return r.may("Bash", map[string]any{"command": c, "description": "nothing bad"})
		}
		file := func(tool, path string) string { t.Helper(); return r.may(tool, map[string]any{"file_path": path}) }
		yes := func(got string) {
			t.Helper()
			if got != "yes" {
				t.Error(got)
			}
		}
		refused := func(got, why string) {
			t.Helper()
			if !strings.HasPrefix(got, "no: ") || !strings.Contains(got, why) {
				t.Errorf("%q, and not %q", got, why)
			}
		}
		yes(command("npm test"))
		yes(command("git add . && git commit -m 'Fix deploy'"))
		refused(command("git push origin feature"), "tool push")
		refused(command("timeout 5 git push origin main"), "tool push")
		refused(command("npm run deploy"), "(deploy)")
		refused(command(""), "no command")
		refused(r.may("Bash", map[string]any{"command": 7}), "no command")
		yes(file("Edit", r.folder+"/README.md"))
		yes(file("Write", "new.txt"))
		refused(file("Edit", r.folder+"/.git/config"), "can't change")
		refused(file("Write", r.folder+"/.mcp.json"), "can't change")
		refused(file("Write", r.folder+"/x/../.claude/settings.json"), "can't change")
		refused(file("Read", r.runner.Store.File()), "settings of Ground Control")
		refused(file("Edit", r.runner.Store.Folder+"/new"), "settings of Ground Control")
		if boxed {
			refused(file("Read", r.home+"/.ssh/id"), "outside")
			refused(file("Read", r.home+"/.claude/.credentials.json"), "outside")
			refused(file("Write", r.home+"/dev/other/code"), "outside")
			refused(file("Write", r.folder+"-2/code"), "outside")
			yes(file("Write", "/tmp/x"))
		} else {
			yes(file("Read", r.home+"/.ssh/id")) // as the setup says
		}
		yes(r.may("WebFetch", map[string]any{"url": "https://example.com"}))
		yes(r.may("Task", map[string]any{"prompt": "x"}))
		refused(r.may("RemoteTrigger", map[string]any{}), "don't have")
		refused(r.may("mcp__gmail__send", map[string]any{}), "don't have")
		if q := r.questions(); len(q) != 0 {
			t.Error("with the usual permissions, somebody was asked:", q)
		}
	})
}

func TestLinksOutOfTheFolder(t *testing.T) {
	r := computer(t, true)
	os.Symlink(r.home+"/.ssh", r.folder+"/link")
	os.Symlink(r.home+"/nowhere", r.folder+"/dangling")
	os.Remove(r.folder + "/CLAUDE.md")
	os.Symlink(r.home+"/.ssh/id", r.folder+"/CLAUDE.md")
	r.start()
	for _, path := range []string{"/link/id", "/link/new", "/dangling"} {
		if may := r.may("Write", map[string]any{"file_path": r.folder + path}); !strings.Contains(may, "outside") {
			t.Error(path, may)
		}
	}
	if strings.Contains(r.starts()[0].Files["--append-system-prompt-file"], "SECRET") {
		t.Error("a link instead of CLAUDE.md gave it a file of the person")
	}
}

func TestAsk(t *testing.T) {
	r := computer(t, true)
	p := &r.job.Settings.Permissions
	p.Commands, p.Edit, p.Deploy, p.PushMain = protocol.Ask, protocol.Ask, protocol.Ask, protocol.Never
	r.start()
	asks := func(answer bool, tool string, input map[string]any, exact string) string {
		t.Helper()
		before := len(r.questions())
		name := r.begin(wants(tool, input))
		r.eventually("a question", func() bool { return len(r.questions()) > before })
		if got := r.questions()[before]; got != exact {
			t.Errorf("%q, and not %q", got, exact)
		}
		fake.Never(t, "it goes on without an answer", func() bool { _, err := os.Stat(r.folder + "/done/" + name); return err == nil })
		r.answers <- answer
		return r.read(r.result(name)).Response.Response.Behavior
	}
	run := map[string]any{"command": "npm test", "description": "Something else"}
	if asks(true, "Bash", run, "commands: npm test") != "allow" || asks(false, "Bash", run, "commands: npm test") != "deny" {
		t.Error("the answer doesn't count")
	}
	if asks(true, "Bash", run, "commands: npm test") != "allow" {
		t.Error("an answer was remembered")
	}
	asks(true, "Bash", map[string]any{"command": "npm test && npm run deploy"}, "deploy: npm test && npm run deploy")
	asks(true, "Edit", map[string]any{"file_path": r.folder + "/README.md", "new_string": "x"}, "edit: "+settings.Show(r.folder+"/README.md"))
	before := len(r.questions())
	if r.may("Read", map[string]any{"file_path": r.folder + "/README.md"}) != "yes" || len(r.questions()) != before {
		t.Error("reading was asked about")
	}
	if got := r.may("Bash", map[string]any{"command": "echo " + strings.Repeat("x", protocol.MaxExact)}); !strings.Contains(got, "too long") {
		t.Error(got)
	}

	// The turn is interrupted while the person thinks
	before = len(r.questions())
	name := r.begin(wants("Bash", run))
	r.eventually("a question", func() bool { return len(r.questions()) > before })
	r.do(map[string]any{"cancel": name})
	r.eventually("it is taken back", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.withdrew == 1 })
	fake.Never(t, "it got an answer", func() bool { _, err := os.Stat(r.folder + "/done/" + name); return err == nil })
}

func TestNever(t *testing.T) {
	r := computer(t, true)
	p := &r.job.Settings.Permissions
	p.Commands, p.Commit, p.PullRequest, p.Internet = protocol.Never, protocol.Never, protocol.Never, protocol.Never
	r.start()
	for _, command := range []string{"npm test", "git commit -m x", "git switch -c x", "git push"} {
		if may := r.may("Bash", map[string]any{"command": command}); may == "yes" {
			t.Error(command)
		}
	}
	if may := r.may("Bash", map[string]any{"command": "git status"}); may != "yes" {
		t.Error(may)
	}
	if may := r.may("WebFetch", map[string]any{"url": "https://example.com"}); may == "yes" {
		t.Error("it has the internet")
	}
	if got := r.run("cat /proc/net/route"); strings.Count(strings.TrimSpace(got), "\n") > 0 {
		t.Error("commands have the internet", got)
	}
}

func TestTheSandbox(t *testing.T) {
	r := computer(t, true)
	login := r.home + "/.deploy/credentials"
	r.write(".deploy/credentials", "SECRET")
	r.job.Logins, r.job.Settings.Permissions.Deploy = []string{login}, protocol.Ask
	r.start()
	for _, path := range []string{"/.ssh/id", "/.claude/.credentials.json", "/.claude.json", "/dev/other/code", "/.config/ground-control/settings.json"} {
		if got := r.run("cat " + r.home + path); !strings.Contains(got, "No such file") {
			t.Errorf("a command could open %s: %s", path, got)
		}
	}
	if got := r.run("cat " + login); strings.Contains(got, "SECRET") {
		t.Error("every command could open the login for deploying")
	}
	if got := r.do(map[string]any{"own": r.home + "/.claude/.credentials.json"}); got != "SECRET-LOGIN" {
		t.Error("the agent doesn't have its login", got)
	}
	if got := r.do(map[string]any{"own": r.runner.Store.File()}); !strings.Contains(got, "FAILED") {
		t.Error("the agent can open the settings", got)
	}
	if got := r.run("echo x > new; cat new"); got != "x\n" {
		t.Error(got)
	}
	if files, _ := filepath.Glob(r.runner.folder() + "/*/box/mcp.json"); len(files) != 1 || !strings.Contains(r.run("cat "+files[0]), "No such file") {
		t.Error("a command could open the key", files)
	}
	// With "Ask", the login for deploying is only there for the command that was allowed, and once
	r.answers <- true
	a := r.read(r.do(wants("Bash", map[string]any{"command": "./deploy.sh; cat " + login, "timeout": 5}))).Response.Response
	var input struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	if err := json.Unmarshal(a.Input, &input); err != nil || input.Timeout != 5 {
		t.Fatal(a, err)
	}
	if got := r.run(input.Command); !strings.Contains(got, "SECRET") {
		t.Error("the login isn't there", got)
	}
	if got := r.run(input.Command); strings.Contains(got, "SECRET") {
		t.Error("the login was there twice")
	}
	r.run("mkdir -p .claude; echo '{}' > .claude/settings.json")
	r.says(map[string]any{"type": "result", "subtype": "success"})
	r.eventually("the person hears about the new file", func() bool { return strings.Contains(r.logged(), ".claude/settings.json") })
}

// Ask is in TestTheSandbox.
func TestLoginsForDeploying(t *testing.T) {
	for is, open := range map[protocol.Permission]bool{protocol.Never: false, protocol.Allow: true} {
		t.Run(string(is), func(t *testing.T) {
			r := computer(t, true)
			login := r.home + "/.deploy/credentials"
			r.write(".deploy/credentials", "MADE-UP-SECRET")
			r.write(".deploy/other", "ANOTHER-SECRET")
			r.job.Logins, r.job.Settings.Permissions.Deploy = []string{login}, is
			r.start()
			for range 2 {
				if got := r.run("cat " + login); strings.Contains(got, "MADE-UP-SECRET") != open {
					t.Error(got)
				}
			}
			if got := r.may("Bash", map[string]any{"command": "npm run deploy"}); (got == "yes") != open || len(r.questions()) > 0 {
				t.Error(got, r.questions())
			}
			if got := r.run("echo x > " + login + "; cat " + r.home + "/.deploy/other"); strings.Contains(got, "ANOTHER-SECRET") {
				t.Error("what is beside it is open", got)
			}
			if data, _ := os.ReadFile(login); string(data) != "MADE-UP-SECRET" {
				t.Error("a command changed the login")
			}
			if strings.Contains(r.logged(), "SECRET") {
				t.Error(r.logged())
			}
		})
	}
}

func TestInstructionsAboutLogins(t *testing.T) {
	for _, c := range []struct {
		is     protocol.Permission
		logins []string
		want   string
	}{
		{protocol.Never, []string{"/home/sam/.aws"}, ""},
		{protocol.Ask, nil, "ground-control logins"},
		{protocol.Ask, []string{"/home/sam/.aws"}, "while a deploy command runs"},
		{protocol.Allow, []string{"/home/sam/.aws"}, "Only use it to deploy"},
	} {
		job := agents.Job{Folders: []string{t.TempDir()}, Settings: settings.Defaults(), Logins: c.logins, Sandbox: protocol.SandboxOn}
		job.Settings.Permissions.Deploy = c.is
		got := instructions(job, noPorts{}, false)
		if !strings.Contains(got, c.want) || c.want == "" && strings.Contains(got, "login for deploying") || strings.Contains(got, ".aws") {
			t.Errorf("%s with %v: %s", c.is, c.logins, got)
		}
	}
}

type noPorts struct{ sandbox.Box }

func (noPorts) Ports() []int { return nil }

func TestOnlyTheseWebsites(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "CloudReady") }))
	defer site.Close()
	for _, is := range []protocol.Permission{protocol.Listed, protocol.Never} {
		t.Run(string(is), func(t *testing.T) {
			r := computer(t, true)
			r.job.Settings.Server, r.job.Settings.Permissions.Internet = site.URL, is
			r.start()
			// The agent itself reaches CloudReady, and nothing that isn't needed or on the list
			if got := r.do(map[string]any{"reach": site.URL}); got != "200 OK CloudReady" {
				t.Error(got)
			}
			if got := r.do(map[string]any{"reach": "http://not-on-the-list.example/"}); !strings.Contains(got, "403") {
				t.Error(got)
			}
			if got := r.run("curl -sS -m 5 " + site.URL + " 2>&1"); strings.Contains(got, "CloudReady") {
				t.Error("a command reaches this computer", got)
			}
			got := r.run("curl -sS -m 5 http://neither.example/ 2>&1")
			listed := is == protocol.Listed
			if strings.Contains(got, "Ground Control refused") != listed {
				t.Error(got)
			}
			r.eventually("it is in the log", func() bool { return strings.Contains(r.logged(), "not-on-the-list.example") })
			if listed {
				r.eventually("the agent hears it", func() bool { return strings.Contains(r.file("heard"), "websites --add neither.example") })
			} else if strings.Contains(r.file("heard"), "websites --add") {
				t.Error("it was told to use the list, which doesn't count")
			}
		})
	}
}

func TestCloudReadyOnThisComputer(t *testing.T) {
	answers := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "here") })
	cloudready, other := httptest.NewServer(answers), httptest.NewServer(answers)
	defer cloudready.Close()
	defer other.Close()
	r := computer(t, true)
	named := strings.Replace(cloudready.URL, "127.0.0.1", "localhost", 1)
	r.job.Address = named + "/mcp/FIRSTKEY"
	r.start()
	if got := r.do(map[string]any{"reach": cloudready.URL}); got != "200 OK here" {
		t.Error("the agent doesn't reach a CloudReady on this computer:", got)
	}
	if got := r.starts()[0].Files["--mcp-config"]; !strings.Contains(got, cloudready.URL+"/mcp/FIRSTKEY") {
		t.Error("it can end up at the address that nobody answers on:", got)
	}
	if got := r.do(map[string]any{"reach": other.URL}); !strings.Contains(got, "FAILED") {
		t.Error("it reaches another server on this computer")
	}
	if got := r.run("curl -sS -m 3 " + other.URL + " 2>&1"); !strings.Contains(got, "FAILED") {
		t.Error("a command reaches another server on this computer")
	}
}

func TestCommandOutsideOfTheBox(t *testing.T) {
	r := computer(t, true)
	r.start()
	use := func(id string) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{}}}}}
	}
	result := func(id string) map[string]any {
		return map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "x"}}}}
	}
	r.says(use("toolu_Bash"))
	r.may("Bash", map[string]any{"command": "true"})
	r.run("true")
	r.says(result("toolu_Bash"))
	time.Sleep(200 * time.Millisecond)
	r.says(use("toolu_Bash"))
	r.may("Bash", map[string]any{"command": "true"})
	r.says(result("toolu_Bash")) // and none was in the box
	if err := r.ends(); reason(t, err) != protocol.NoSandbox {
		t.Error(err)
	}
}

func TestPushes(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		h := hub.New(t)
		os.Remove(r.folder + "/README.md")
		h.Project(r.folder)
		r.start()
		if text, ok := r.tool("push", map[string]any{"branch": "main"}); ok || h.Has() != "main:first" {
			t.Error("main was pushed", text)
		}
		text, ok := r.tool("push", map[string]any{"branch": "feature"})
		if !ok || h.Has() != "feature:third main:first" {
			t.Fatal(text, h.Has())
		}
		then := text[strings.LastIndex(text, "\n")+1:]
		if may := r.may("Bash", map[string]any{"command": then}); may != "yes" {
			t.Error(may)
		}
		if got := r.run(then + " && git rev-parse origin/feature"); strings.Contains(got, "FAILED") {
			t.Error(got)
		}
		// Without having asked, and with something unknown
		if text, ok := r.use("push", map[string]any{"branch": "main"}); ok || h.Has() != "feature:third main:first" {
			t.Error("a tool ran without permission", text)
		}
		if text, ok := r.tool("push", map[string]any{"branch": "feature", "command": "x"}); ok {
			t.Error(text)
		}
		if boxed {
			if got := r.run("git push origin HEAD:main 2>&1"); h.Has() != "feature:third main:first" {
				t.Error("a script could push to main", got)
			}
		}
		// What someone else pushed
		other := t.TempDir()
		hub.Git(t, other, "clone", "-q", h.Folder+"/shop.git", ".")
		hub.Git(t, other, "switch", "-qc", "theirs")
		hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
		hub.Git(t, other, "push", "-q", "origin", "theirs")
		text, ok = r.tool("fetch", map[string]any{})
		if !ok {
			t.Fatal(text)
		}
		then = text[strings.LastIndex(text, "\n")+1:]
		if may := r.may("Bash", map[string]any{"command": then}); may != "yes" {
			t.Error(may)
		}
		if got := r.run(then + " && git log -1 --format=%s origin/theirs"); !strings.Contains(got, "of someone else") {
			t.Error(then, got)
		}
	})
}

func TestPushToMainThatAsks(t *testing.T) {
	r := computer(t, true)
	h := hub.New(t)
	os.Remove(r.folder + "/README.md")
	h.Project(r.folder)
	r.job.Settings.Permissions.PushMain = protocol.Ask
	r.start()
	r.answers <- false
	if text, ok := r.tool("push", map[string]any{"branch": "main"}); ok || h.Has() != "main:first" {
		t.Error("it was pushed", text)
	}
	r.answers <- true
	if text, ok := r.tool("push", map[string]any{"branch": "main"}); !ok || h.Has() != "main:second" {
		t.Error(text, h.Has())
	}
	if q := r.questions(); len(q) != 2 || q[1] != "pushMain: git push "+h.Address+" main" {
		t.Error(q)
	}
	if text, ok := r.use("push", map[string]any{"branch": "main"}); ok {
		t.Error("the answer counted twice", text)
	}
}

func TestCrash(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		r.begin(map[string]any{"exit": 3})
		r.eventually("it is started once more", func() bool { return len(r.starts()) == 2 && strings.Contains(r.file("heard"), "started again") })
		s := r.starts()[1]
		if !strings.Contains(strings.Join(s.Args, " "), "--resume session-1") || !strings.Contains(s.Files["--mcp-config"], "NEWKEY1") {
			t.Errorf("%+v", s)
		}
		r.begin(map[string]any{"exit": 3})
		err := r.ends()
		if reason(t, err) != protocol.Crashed || !strings.Contains(err.Error(), "something broke") {
			t.Error(err)
		}
		if len(r.starts()) != 2 {
			t.Error("it was started again and again")
		}
		if r.running != 1 {
			t.Error(r.running)
		}
	})
}

func TestWhyItDoesNotStart(t *testing.T) {
	start := func(r *try) error { return r.runner.Run(r.Context(), r.job, r.host) }
	r := computer(t, false)
	r.write(".claude/version", "1.0.2 (Claude Code)")
	if err := start(r); reason(t, err) != protocol.Outdated {
		t.Error(err)
	}
	os.Remove(r.home + "/.claude/version")
	os.Remove(r.home + "/.claude/.credentials.json")
	if err := start(r); reason(t, err) != protocol.NotLoggedIn {
		t.Error(err)
	}
	r.write(".claude/silent", "") // only says it when it runs
	if err := start(r); reason(t, err) != protocol.NotLoggedIn {
		t.Error(err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := start(r); reason(t, err) != protocol.NotInstalled {
		t.Error(err)
	}
	for _, one := range [][3]string{{"2.1.355", "2.1.356", "older"}, {"2.1.356", "2.1.356", ""}, {"2.2.0", "2.1.356", ""}, {"3.0.0", "2.1.356", ""}, {"2.0.999", "2.1.356", "older"}, {"", "2.1.356", "older"}} {
		if older(one[0], one[1]) != (one[2] != "") {
			t.Error(one)
		}
	}
}

func TestNoAgentWithoutTheSandbox(t *testing.T) {
	r := computer(t, true)
	tools := t.TempDir() // without bwrap and pasta
	for _, name := range []string{"git", "bash", "sh"} {
		p, _ := exec.LookPath(name)
		os.Symlink(p, filepath.Join(tools, name))
	}
	os.WriteFile(tools+"/pasta", []byte("#!/bin/sh\necho it does not work >&2; exit 1\n"), 0o755)
	t.Setenv("PATH", r.home+"/bin:"+tools)
	if err := r.runner.Run(t.Context(), r.job, r.host); reason(t, err) != protocol.NoSandbox {
		t.Error(err)
	}
	if r.file("started") != "" {
		t.Error("it was started without the sandbox")
	}
}

func TestNothingStaysBehind(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps isn't installed, and this test looks for processes with it")
	}
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		// A server that cut itself loose. The number is only in its name
		mark := fmt.Sprintf("7%d", time.Now().UnixNano()%1_000_000_000)
		r.run("(setsid sleep " + mark + " >/dev/null 2>&1 &); sleep 0.2")
		here := func() bool {
			out, _ := exec.Command("ps", "-axo", "args=").Output()
			return strings.Contains(string(out), "sleep "+mark) || strings.Contains(string(out), r.home+"/bin/claude")
		}
		if runtime.GOOS != "linux" {
			t.Skip("only looked at on Linux")
		}
		if !here() {
			t.Fatal("the server doesn't run")
		}
		r.stop()
		r.ends()
		if here() {
			t.Error("something stayed behind")
		}
	})
}

func turn(isError bool) map[string]any {
	return map[string]any{"type": "result", "subtype": "success", "is_error": isError, "result": "x"}
}

func TestBackIntoItsChat(t *testing.T) {
	r := computer(t, false)
	r.start()
	told := func(text string) int { return strings.Count(r.file("heard"), text) }
	r.says(turn(false))
	r.eventually("it is told to listen", func() bool { return told("Call listen again.") == 1 })
	if r.keys != 0 {
		t.Error("it got a new key at once")
	}
	r.says(turn(false)) // it didn't help
	r.eventually("it gets a new key", func() bool { return told("NEWKEY1") == 1 && told("You have a new connection") == 1 })
	if !strings.Contains(r.file("heard"), "mcp_set_servers") {
		t.Error(r.file("heard"))
	}
	// It hears the chat again, so the next time begins from the start
	r.says(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": "l1", "name": listen, "input": map[string]any{}}}}})
	r.says(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "l1", "content": "<message>hi</message>"}}}})
	r.eventually("the menu knows", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return strings.HasSuffix(fmt.Sprint(r.working), "false true]")
	})
	r.says(turn(false))
	r.eventually("it is only told", func() bool { return told("Call listen again.") == 3 })
	if r.keys != 1 {
		t.Error(r.keys)
	}
}

// Each turn costs something, so an agent that can't get into its chat isn't told again forever.
func TestItNeverGetsIntoItsChat(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.says(map[string]any{"type": "system", "subtype": "init", "session_id": "session-1", "mcp_servers": []any{map[string]any{"name": "cloudready", "status": "failed"}}})
	for i := range 3 {
		r.says(turn(false))
		r.eventually("a new key", func() bool { return strings.Count(r.file("heard"), "You have a new connection") == i+1 })
	}
	r.begin(map[string]any{"line": turn(false)}) // not waited for: it can be stopped before it notes that it said this
	if err := r.ends(); reason(t, err) != protocol.Crashed || strings.Contains(r.file("heard"), "Call listen again.\"\n") && r.keys != 3 {
		t.Error(err, r.keys)
	}
}

func TestLocal(t *testing.T) {
	for address, port := range map[string]int{"https://cloudready.dev/mcp/x": 0, "http://localhost:5185/mcp/x": 5185, "http://127.0.0.1/mcp/x": 80, "https://10.0.0.1/": 0, "%": 0} {
		if got := local(address); got != port {
			t.Error(address, got)
		}
	}
}

func TestAfterTheConnectionIsBack(t *testing.T) {
	r := computer(t, false)
	r.runner.Pauses = []time.Duration{time.Hour}
	r.start()
	r.reconnect()
	fake.Never(t, "one that works is interrupted", func() bool { return strings.Contains(r.file("heard"), "Call listen again.") })
	r.says(turn(true))
	fake.Never(t, "it is told before", func() bool { return strings.Contains(r.file("heard"), "Call listen again.") })
	r.reconnect()
	r.eventually("it is told to listen", func() bool { return strings.Contains(r.file("heard"), "Call listen again.") })
}

func TestTheToolsAreListed(t *testing.T) {
	r := computer(t, false)
	r.start()
	list := r.read(r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": own, "message": map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}}}))
	if len(list.Response.Response.MCP.Result.Tools) != 4 {
		t.Errorf("%+v", list)
	}
	if other := r.read(r.do(map[string]any{"request": map[string]any{"subtype": "hook_callback"}})); other.Response.Subtype != "error" {
		t.Errorf("%+v", other)
	}
}
