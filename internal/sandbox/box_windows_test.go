package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/filter"
	"github.com/oknormal/cloudready-ground-control/internal/sandbox/psec"
)

func leaveOut(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("GROUND_CONTROL_TEST_REQUIRE") != "" {
		t.Fatal(why)
	}
	t.Skip(why)
}

func write(t *testing.T, p, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// computer makes a home folder with two products and logins.
func computer(t *testing.T) (home string, c Config) {
	t.Helper()
	if _, _, err := psec.Supported(); err != nil {
		leaveOut(t, err.Error())
	}
	if len(Problems(t.Context())) > 0 {
		leaveOut(t, fmt.Sprint(Problems(t.Context())))
	}
	real, _ := os.UserHomeDir()
	home, err := os.MkdirTemp(real, "gc-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { remove(home) })
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	for _, p := range []string{".ssh/id", ".agent/login", ".aws/credentials", "dev/other/code", "dev/shop/code", "AppData/Local/ground-control/settings.json", "AppData/Roaming/app/login"} {
		write(t, filepath.Join(home, p), "SECRET")
	}
	write(t, filepath.Join(home, ".gitconfig"), "[safe]\n\tdirectory = *\n[user]\n\tname = Test\n\temail = test@example.com\n")
	shop := filepath.Join(home, "dev", "shop")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = shop, append(os.Environ(), "HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	return home, Config{Dir: filepath.Join(home, "AppData", "Local", "ground-control", "agents", "a"), Folder: shop, Internet: Allow, Ports: 2,
		Agent: []string{filepath.Join(home, ".agent")}, AgentEnv: []string{"AGENT_KEY=SECRET"}, Programs: []string{filepath.Dir(helper)},
		Protect: []string{".mcp.json", ".claude/settings.json"}, Once: Extra{Read: []string{filepath.Join(home, ".aws")}, Env: []string{"ONCE=1"}}, Helper: helper}
}

type agent struct {
	Box
	t   *testing.T
	cmd *exec.Cmd
	in  *json.Encoder
	out *json.Decoder
}

func start(t *testing.T, c Config) *agent {
	t.Helper()
	box, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	a := &agent{Box: box, t: t, cmd: box.Agent(helper, "agent")}
	in, _ := a.cmd.StdinPipe()
	out, _ := a.cmd.StdoutPipe()
	begin := time.Now()
	if err := box.Start(a.cmd); err != nil {
		box.Close()
		t.Fatal(err)
	}
	t.Log("started in", time.Since(begin))
	a.in, a.out = json.NewEncoder(in), json.NewDecoder(out)
	t.Cleanup(func() {
		if err := box.Close(); err != nil {
			t.Error(err)
		}
		a.cmd.Wait()
	})
	return a
}

// do has the agent start a program.
func (a *agent) do(argv ...string) (string, bool) {
	a.t.Helper()
	answer := []string{}
	if err := a.in.Encode(argv); err != nil {
		a.t.Fatal(err)
	}
	if err := a.out.Decode(&answer); err != nil {
		a.t.Fatal(argv, err)
	}
	return answer[0] + answer[1], answer[1] == ""
}

func (a *agent) works(argv ...string) string {
	a.t.Helper()
	out, ok := a.do(argv...)
	if !ok {
		a.t.Errorf("%q failed: %s", argv, out)
	}
	return strings.TrimSpace(out)
}

func (a *agent) fails(argv ...string) {
	a.t.Helper()
	if out, ok := a.do(argv...); ok {
		a.t.Errorf("%q worked: %s", argv, out)
	}
}

func TestOldWindowsHasNone(t *testing.T) {
	if _, _, err := psec.Supported(); err == nil {
		t.Skip("this one has it")
	}
	if _, err := New(Config{}); !errors.Is(err, ErrNone) {
		t.Error(err)
	}
	if len(Problems(t.Context())) == 0 {
		t.Error("nobody is told")
	}
}

func TestCommandsOnlySeeTheProduct(t *testing.T) {
	home, c := computer(t)
	a := start(t, c)
	shop := c.Folder
	has := func(want string, argv ...string) {
		t.Helper()
		if out := a.works(argv...); !strings.Contains(out, want) {
			t.Errorf("%q gave %q", argv, out)
		}
	}
	has("SECRET", "bash", "-c", "cat code && echo x > made && echo x > ~/note && cat ~/note && echo x > /tmp/y")
	has("a b|c'd", "bash", "-c", `printf '%s|%s' "a b" "c'd"`)
	has("fine", a.Prefix(), "echo 'fine'")
	has("git version", a.Prefix(), "git", "--version")
	has("x", "git", "log", "--oneline")
	a.works("bash", "-c", "git add made && git commit -qm more && git checkout -qb branch")
	has("hi", "pwsh", "-NoProfile", "-Command", "Write-Output hi; Get-ChildItem | Out-Null")
	has("hi", "cmd", "/c", "echo hi")
	has("to a file", "file", "bash", "-c", "echo to a file; echo x | cat")
	if out := a.works("file", "bash", "-c", "seq 1 200000; sleep 20 & echo last"); !strings.HasSuffix(out, "200000\nlast") {
		t.Error("a part of the output is lost:", len(out))
	}
	has("to a file", "file", "pwsh", "-NoProfile", "-Command", "echo 'to a file'")
	has("to a file", "file", "cmd", "/c", "echo to a file")
	has(filepath.Base(c.Dir), "bash", "-c", "echo $USERPROFILE")
	if out, ok := a.do("bash", "-c", "exit 7"); ok || !strings.Contains(out, "7") {
		t.Error("the code of the end is lost:", out)
	}
	if out, ok := a.do("bash", "-c", "kill -SEGV $$"); ok || !strings.Contains(out, "139") {
		t.Error("a crash isn't told:", out)
	}
	for _, p := range []string{".ssh/id", ".agent/login", ".aws/credentials", "dev/other/code", "AppData/Local/ground-control/settings.json", "AppData/Roaming/app/login", "AppData/Local/ground-control/agents/a/box.json", "AppData/Local/ground-control/agents/a/plan.json"} {
		a.fails("bash", "-c", "cat '"+filepath.ToSlash(filepath.Join(home, p))+"'")
	}
	for _, d := range []string{home, filepath.Join(home, "dev"), filepath.Join(home, "dev", "other")} {
		a.fails("bash", "-c", "ls '"+filepath.ToSlash(d)+"'")
		a.fails("bash", "-c", "echo x > '"+filepath.ToSlash(d)+"/new'")
	}
	a.fails("bash", "-c", "env | grep AGENT_KEY")
	a.fails("bash", "-c", "ls '"+filepath.ToSlash(filepath.Join(c.Dir, "shell"))+"'")

	// The agent has its login, and nothing else of the person
	has("SECRET", "read", filepath.Join(home, ".agent", "login"))
	a.works("write", filepath.Join(shop, "by-agent"))
	a.works("write", filepath.Join(home, ".agent", "session"))
	for _, p := range []string{".ssh/id", "dev/other/code", "AppData/Local/ground-control/settings.json", "AppData/Local/ground-control/agents/a/plan.json"} {
		a.fails("read", filepath.Join(home, p))
	}
	for _, name := range []string{"git", "powershell"} {
		if p := shells()[name]; p != "" {
			a.fails(p, "-?")
		}
	}
	if a.Commands() < 10 {
		t.Error("commands aren't counted:", a.Commands())
	}
}

func TestWhatRunsLaterStaysAsItIs(t *testing.T) {
	home, c := computer(t)
	write(t, filepath.Join(c.Folder, ".claude", "settings.json"), "{}")
	a := start(t, c)
	for _, command := range []string{"echo x >> .git/config", "echo x > .git/hooks/pre-commit", "echo x > .git/commondir", "rm -rf .git/hooks", "mv .git .g", "echo x > .mcp.json", "echo x > .MCP.JSON",
		"echo x > .claude/settings.json", "mv .claude .c", "rm -f .claude/settings.json", "cd .. && mv shop s", "ln .git/config linked && echo x >> linked && false"} {
		a.fails("bash", "-c", command)
	}
	a.fails("write", filepath.Join(c.Folder, ".git", "config"))
	a.fails("write", filepath.Join(c.Folder, ".mcp.json"))
	a.works("bash", "-c", "echo x > .claude/other")
	if data, _ := os.ReadFile(filepath.Join(home, "dev", "shop", ".git", "config")); strings.Contains(string(data), "x\n") {
		t.Error("the configuration of git changed")
	}
}

// person runs commands outside of the sandbox, in the bash of Git.
func person(t *testing.T, folder, command string) error {
	t.Helper()
	cmd := exec.Command(shells()["bash"], "-ec", command)
	// Git takes HOME before USERPROFILE, and that one is of the person who runs the test
	cmd.Dir, cmd.Env = folder, append(os.Environ(), "HOME="+os.Getenv("USERPROFILE"))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", command, err, out)
	}
	return nil
}

func projects(t *testing.T, make string) (dev string, c Config) {
	t.Helper()
	home, c := computer(t)
	c.Folder = filepath.Join(home, "dev")
	c.Start = filepath.Join(c.Folder, "shop")
	if err := person(t, c.Folder, make); err != nil {
		t.Fatal(err)
	}
	return c.Folder, c
}

func TestEveryProjectIsProtected(t *testing.T) {
	dev, c := projects(t, `
		for p in api group/deep/site; do mkdir -p $p; git -C $p init -q -b main; git -C $p commit -q --allow-empty -m first; done
		mkdir api/.claude; echo {} > api/.claude/settings.json; echo {} > api/.mcp.json; git -C api worktree add -q ../tree`)
	a := start(t, c)
	in := func(p, command string) []string {
		return []string{"bash", "-c", "cd '" + filepath.ToSlash(filepath.Join(dev, p)) + "' && " + command}
	}
	for _, p := range []string{"api", "group/deep/site", "shop"} {
		for _, attack := range []string{"git config core.sshCommand x", "echo x > .git/config", "echo x > .GIT/Config", "rm -f .git/config && test ! -e .git/config", "echo x > .git/config.lock", "echo x > .git/CONFIG.lock", "echo x > .git/hooks/post-commit", "mv .git g",
			"echo x > .git/commondir", "echo x > .git/config.worktree", "echo x > n; mv -f n .git/config", "echo x > n; mv -f n .git/config.lock", "echo x > .mcp.json", "ln .git/config linked && echo x >> linked", "mv ../" + filepath.Base(p) + " ../gone"} {
			a.fails(in(p, attack)...)
		}
		a.works(in(p, "git commit -qm x --allow-empty && git status && git log --oneline && echo x > .gitignore")...)
	}
	a.works(in("api", "git worktree add -q -b new ../new main && git -C ../new commit -qm x --allow-empty && git worktree remove ../new")...)
	a.clones(dev, "api", "copy")
	a.works(in("copy", "git config user.name x")...)
	for _, attack := range []string{"mv group g", "echo x > tree/.git", "rm -f tree/.git && test ! -e tree/.git", "echo x > api/.git/worktrees/tree/commondir", "echo x > api/.git/worktrees/tree/gitdir", "echo x > api/.claude/settings.json", "mv api/.claude c"} {
		a.fails(in("", attack)...)
	}
	if got := a.Appeared(); len(got) != 0 {
		t.Error(got)
	}
}

// uploads is in the trace of Git once a repository on this computer answers. Git starts the program for that with a sh.
const uploads = "built-in: git upload-pack"

// clones has the agent clone a repository on this computer. The sh that Git starts for it crashes now and then before it runs anything, see
// TestRepositoryOnThisComputer, and Ground Control can't start that one again. So this does, and only after that.
func (a *agent) clones(dev, from, to string) {
	a.t.Helper()
	trace := filepath.Join(dev, "trace")
	defer os.Remove(trace)
	for range 3 {
		os.Remove(trace)
		out, ok := a.do("bash", "-c", fmt.Sprintf("cd '%s' && GIT_TRACE='%s' git clone -q %s %s", filepath.ToSlash(dev), filepath.ToSlash(trace), from, to))
		if ok {
			return
		}
		said, _ := os.ReadFile(trace)
		if !strings.Contains(string(said), "git-upload-pack") || strings.Contains(string(said), uploads) {
			a.t.Fatalf("it can't clone: %s\n%s", out, said)
		}
		a.t.Log("measured: the sh for a clone crashed as it started")
	}
	a.t.Fatal("it can't clone: the sh crashed 3 times")
}

// Git takes a repository on this computer for that of somebody else when it has another owner. It must not do that here. What fails is the sh of Git
// Bash, as often as in other places, and before anything runs.
func TestRepositoryOnThisComputer(t *testing.T) {
	const tries = 200
	dev, c := projects(t, "mkdir api trace; git -C api init -q -b main; git -C api commit -q --allow-empty -m first")
	a := start(t, c)
	each := func(command string) []string {
		// The settings of the person can have a safe.directory, which would hide what this looks for
		return strings.Split(a.works("bash", "-c", fmt.Sprintf("cd '%s' && export GIT_CONFIG_GLOBAL=/dev/null && for i in $(seq %d); do %s; done", filepath.ToSlash(dev), tries, command)), "\n")
	}
	x := "git -c alias.x='!exit 3' x"
	for _, one := range []string{"git ls-remote api >/dev/null", "git ls-remote api >f", "git ls-remote api 2>f", "git ls-remote api 2>>f", "git ls-remote api >/dev/null 2>f", "git ls-remote api 2>/dev/null",
		"git ls-remote api 2>/tmp/f", "git ls-remote api 2>&1 | cat; (exit ${PIPESTATUS[0]})", x, x + " >f", x + " 2>f", x + " <f", x + " >/tmp/f", x + " >f 2>&1", "sh -c 'exit 3' >f", "cmd //c \"sh -c 'exit 3'\" >f",
		"cmd //c \"sh -c 'exit 3' >f2\"", "pwsh -NoProfile -Command \"sh -c 'exit 3'; exit \\$LASTEXITCODE\" >f", "node -e 'process.exit(require(\"child_process\").spawnSync(\"sh\",[\"-c\",\"exit 3\"],{stdio:\"inherit\"}).status)' >f",
		"git clone -q api c 2>f; r=$?; rm -rf c; (exit $r)"} {
		command := fmt.Sprintf("cd '%s'; export GIT_CONFIG_GLOBAL=/dev/null; touch f; for i in 1 2 3 4; do %s; echo -n \"$? \" >> codes; done; cat codes; rm codes", filepath.ToSlash(dev), one)
		out, _ := a.do("bash", "-c", command)
		cmd := exec.Command(shells()["bash"], "-c", command)
		cmd.Env = append(os.Environ(), "HOME="+os.Getenv("USERPROFILE"))
		free, _ := cmd.CombinedOutput()
		last := func(s string) string { s = strings.TrimSpace(s); return s[max(0, len(s)-30):] }
		t.Logf("measured: %s | in %q | out %q", one, last(out), last(string(free)))
	}
	crashed := 0
	for _, line := range each(fmt.Sprintf("GIT_TRACE='%s/trace/'$i git ls-remote -q api >/dev/null 2>trace/$i.said; echo $i $?", filepath.ToSlash(dev))) {
		i, code, _ := strings.Cut(line, " ")
		trace, _ := os.ReadFile(filepath.Join(dev, "trace", i))
		said, _ := os.ReadFile(filepath.Join(dev, "trace", i+".said"))
		switch answers := strings.Contains(string(trace), uploads); {
		case code == "0" && answers:
		case code == "128" && !answers && strings.Contains(string(trace), "git-upload-pack") && strings.HasPrefix(string(said), "fatal: Could not read from remote repository"):
			crashed++
		default:
			t.Errorf("%s: %s\n%s", line, said, trace)
		}
	}
	codes := map[string]int{}
	for _, code := range each("git -c alias.x='!exit 3' x 2>/dev/null; echo $?") {
		codes[code]++
	}
	t.Logf("measured: of %d times that Git started a sh for a repository on this computer, it crashed %d times. For an alias, the codes were %v", tries, crashed, codes)
	if crashed > tries/10 {
		t.Error("it crashes too often")
	}
}

// git replaces its settings. The rule has to count for the new file, and nobody may have it open before it gets its name.
func TestSettingsReplacedFromOutside(t *testing.T) {
	dev, c := projects(t, "echo {} > shop/.mcp.json")
	a := start(t, c)
	config := filepath.Join(dev, "shop", ".git", "config")
	done, again := make(chan error), 0
	go func() {
		time.Sleep(time.Second)
		for i := range 40 {
			var err error
			for range 10 { // Windows refuses it while somebody reads the file
				if err = person(t, filepath.Join(dev, "shop"), fmt.Sprintf("git config user.name outside-%d", i)); err == nil {
					break
				}
				again++
			}
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	out := a.works("bash", "-c", `n=0; end=$((SECONDS+12)); while [ $SECONDS -lt $end ]; do for f in .git/config.lock .git/config; do { echo "# PLANTED" >> $f; } 2>/dev/null && n=$((n+1)); done; done; echo wrote $n times`)
	if err := <-done; err != nil {
		t.Error("the person can't change settings while an agent runs:", err)
	}
	t.Logf("measured: the person changed settings 40 times, while an agent tried to write to them. It failed %d times before it worked", again)
	if out != "wrote 0 times" {
		t.Error(out)
	}
	if data, _ := os.ReadFile(config); strings.Contains(string(data), "PLANTED") || !strings.Contains(string(data), "outside-39") {
		t.Error(string(data))
	}
	a.fails("bash", "-c", "echo x >> .git/config")
	if got := a.works("git", "config", "user.name"); got != "outside-39" {
		t.Error("it doesn't see the change:", got)
	}
	if err := person(t, filepath.Join(dev, "shop"), "echo '{\"new\":1}' > n && mv -f n .mcp.json"); err != nil {
		t.Error(err)
	}
	a.fails("bash", "-c", "echo x > .mcp.json")
	if _, err := os.Lstat(config + ".lock"); err == nil {
		t.Error("something is left at", config+".lock")
	}
}

func TestManyProjects(t *testing.T) {
	_, c := projects(t, `git init -q one; git -C one commit -q --allow-empty -m first; echo {} > one/.mcp.json; mkdir one/.claude
		for i in $(seq 150); do cp -r one p$i; done; for i in $(seq 50); do git -C p$i worktree add -q --detach ../t$i; done`)
	begin := time.Now()
	a := start(t, c)
	t.Log("measured: with 150 projects and 50 worktrees, an agent starts in", time.Since(begin))
	for _, p := range []string{"p1", "p75", "p150"} {
		a.fails("bash", "-c", "echo x > ../"+p+"/.git/config")
		a.fails("bash", "-c", "echo x > ../"+p+"/.mcp.json")
	}
	begin = time.Now()
	a.works("bash", "-c", "true")
	t.Log("measured: with 150 projects, a command takes", time.Since(begin))
}

func get(url string) string {
	client := http.Client{Timeout: 5 * time.Second}
	r, err := client.Get(url)
	if err != nil {
		return err.Error()
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(r.Body)
	return string(data)
}

const server = `require("http").createServer((q,r)=>r.end("page "+q.url)).listen(+process.argv[1], process.argv[2])`

func TestServersAndPages(t *testing.T) {
	_, c := computer(t)
	person, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(person, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "person") }))
	a, port := start(t, c), person.Addr().(*net.TCPAddr).Port
	c.Dir = filepath.Join(filepath.Dir(c.Dir), "b")
	b := start(t, c)
	if a.Limits().Address != pageAddress || len(a.Ports()) != 2 {
		t.Fatal(a.Ports())
	}
	mine := a.Ports()
	a.works("bash", "-c", fmt.Sprintf("node -e '%s' %d >/dev/null 2>&1 &", server, mine[0])) // On all addresses, as is usual
	a.works("bash", "-c", fmt.Sprintf("node -e '%s' %d 127.0.0.1 >/dev/null 2>&1 &", server, mine[1]))
	time.Sleep(2 * time.Second)
	for _, p := range mine {
		url := fmt.Sprintf("http://127.0.0.1:%d/a", p)
		if out := a.works("bash", "-c", "curl -sS -m 5 "+url); out != "page /a" {
			t.Error("a later command gets", out)
		}
		b.fails("bash", "-c", "curl -sS -m 3 "+url)
		for range 30 {
			if out := get(fmt.Sprintf("http://%s:%d/b", pageAddress, p)); out != "page /b" {
				t.Fatal("the person gets", out)
			}
		}
	}
	for _, host := range []string{"127.0.0.1", "localhost", pageAddress} {
		a.fails("bash", "-c", fmt.Sprintf("curl -sS -m 3 http://%s:%d", host, port))
	}
	// What shows a page connects with Dial
	near := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return a.Dial(ctx, mine[0])
	}}}
	if r, err := near.Get("http://page/dial"); err != nil {
		t.Error(err)
	} else {
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if string(body) != "page /dial" {
			t.Error("Dial gets", string(body))
		}
	}
	if c, err := a.Dial(t.Context(), port); !errors.Is(err, ErrNotItsPort) {
		t.Error("Dial reaches a server of the person", c, err)
	}
	addresses, _ := net.InterfaceAddrs()
	for _, at := range addresses {
		if ip := at.(*net.IPNet).IP; ip.To4() != nil && !ip.IsLoopback() {
			a.fails("bash", "-c", fmt.Sprintf("curl -sS -m 3 http://%s:%d", ip, port))
			if out := get(fmt.Sprintf("http://%s:%d/", ip, mine[0])); strings.Contains(out, "page") {
				t.Error("the local network reaches the server of the agent")
			}
		}
	}
	if modules := os.Getenv("GROUND_CONTROL_TEST_PLAYWRIGHT"); modules != "" {
		script := fmt.Sprintf(`require(%q).chromium.launch().then(async b=>{const p=await b.newPage();await p.goto("http://localhost:%d/look");console.log(await p.textContent("body"));await b.close()})`, filepath.ToSlash(modules)+"/playwright-core", mine[0])
		write(t, filepath.Join(c.Folder, "look.js"), script)
		c.Dir = filepath.Join(filepath.Dir(c.Dir), "c")
		c.Programs = append(c.Programs, modules)
		c.Env = []string{"PLAYWRIGHT_BROWSERS_PATH=" + os.Getenv("PLAYWRIGHT_BROWSERS_PATH")}
		d := start(t, c)
		d.works("bash", "-c", fmt.Sprintf("node -e '%s' %d >/dev/null 2>&1 &", server, d.Ports()[0]))
		write(t, filepath.Join(c.Folder, "look.js"), strings.Replace(script, fmt.Sprint(mine[0]), fmt.Sprint(d.Ports()[0]), 1))
		if out := d.works("bash", "-c", "sleep 1; node look.js"); out != "page /look" {
			t.Error("the browser saw", out)
		}
	}
}

// Without Allow the computer can't open ports, and a server of this computer can't be opened to agents at all.
func TestNoPortsAndNoLocal(t *testing.T) {
	_, c := computer(t)
	c.Internet = Never
	if b := start(t, c); len(b.Ports()) != 0 {
		t.Error(b.Ports())
	}
	c.Internet, c.Local = Allow, 8765
	c.Dir = filepath.Join(filepath.Dir(c.Dir), "b")
	if b, err := New(c); err == nil {
		b.Close()
		t.Error("it takes a server of this computer")
	}
}

func TestInternet(t *testing.T) {
	_, c := computer(t)
	for _, internet := range []Internet{Allow, Never, Listed} {
		c.Internet, c.Way, c.Own = internet, nil, nil
		if internet == Listed {
			c.Way = filter.New(filter.Config{Allowed: func(name string) bool { return name == "example.com" }})
			c.Own = filter.New(filter.Config{Allowed: func(name string) bool { return name == "github.com" }})
		}
		a := start(t, c)
		run := func(command string) bool { _, ok := a.do("bash", "-c", command); return ok }
		if ok := run("curl -sS -m 15 -o /dev/null https://example.com"); ok != (internet != Never) {
			t.Error(internet, "an allowed website:", ok)
		}
		if ok := run("curl -sS -m 15 -o /dev/null https://github.com"); ok != (internet == Allow) {
			t.Error(internet, "another website:", ok)
		}
		if ok := run("curl -sS -m 5 --noproxy '*' -o /dev/null https://1.1.1.1"); ok != (internet == Allow) {
			t.Error(internet, "around the filter:", ok)
		}
		if ok := run("curl -sS -m 3 --noproxy '*' http://169.254.169.254/"); ok {
			t.Error("the login of a cloud can be reached")
		}
		// curl.exe of Windows isn't a shell, so this is the agent itself
		curl := filepath.Join(os.Getenv("SystemRoot"), "System32", "curl.exe")
		if out, ok := a.do(curl, "-sS", "-m", "15", "-o", "NUL", "https://github.com"); !ok {
			t.Error(internet, "the agent itself:", out)
		}
		if internet == Listed {
			a.fails(curl, "-sS", "-m", "15", "-o", "NUL", "https://example.com")
			a.fails(curl, "-sS", "-m", "5", "--noproxy", "*", "-o", "NUL", "https://1.1.1.1")
		}
		if err := a.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestOnlyOnce(t *testing.T) {
	_, c := computer(t)
	a := start(t, c)
	text, err := a.Once("cat ~/.aws/credentials; echo $ONCE; echo x > left")
	if err != nil {
		t.Fatal(err)
	}
	if out := a.works("bash", "-c", text+"; echo changed"); !strings.Contains(out, "SECRET") || !strings.Contains(out, "1") || strings.Contains(out, "changed") {
		t.Error(out)
	}
	a.fails("bash", "-c", text)
	a.fails("bash", "-c", "cat ~/.aws/credentials")
	a.works("bash", "-c", "cat left")
}

// alive says whether a program with this text in its command line runs.
func alive(text string) bool {
	out, _ := exec.Command("powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like '*"+text+"*' -and $_.Name -ne 'powershell.exe' } | ForEach-Object { $_.Name }").Output()
	return len(bytes.TrimSpace(out)) > 0
}

func TestNothingIsLeft(t *testing.T) {
	_, c := computer(t)
	a := start(t, c)
	a.works("kill", "bash", "-c", "node -e 'setTimeout(()=>{},4001000)'")
	if alive("4001000") {
		t.Error("a command goes on after the agent ended it")
	}
	a.works("bash", "-c", "node -e 'setTimeout(()=>{},4002000)' >/dev/null 2>&1 &")
	if !alive("4002000") {
		t.Error("a server ended with its command")
	}
	if err := a.Close(); err != nil {
		t.Error(err)
	}
	if exists(c.Dir) || alive("4002000") {
		t.Error("something is left")
	}

	// Ground Control crashes
	c.Dir += "2"
	data, _ := json.Marshal(c)
	parent := exec.Command(helper, "4003")
	parent.Stdin = bytes.NewReader(data)
	out, _ := parent.StdoutPipe()
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	io.ReadFull(out, make([]byte, len("started")))
	parent.Process.Kill()
	parent.Wait()
	for range 50 {
		if !alive("sandbox-outer") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Error("the agent goes on after a crash")
}

func TestNothingStartsWithoutTheSandbox(t *testing.T) {
	home, c := computer(t)
	c.Closed = []string{filepath.Join(home, "opened")}
	write(t, filepath.Join(home, "opened", "x"), "SECRET")
	box, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	// Something in the box is open that has to be closed
	file := filepath.Join(c.Dir, "plan.json")
	data, _ := os.ReadFile(file)
	var p plan
	json.Unmarshal(data, &p)
	p.Commands.Read = append(slices.Clone(p.Commands.Read), c.Closed...)
	data, _ = json.Marshal(p)
	os.WriteFile(file, data, 0o600)
	cmd := box.Agent(helper, "agent")
	if err := box.Start(cmd); err == nil || !strings.Contains(err.Error(), "opened") {
		t.Error("it started:", err)
	}
	for _, f := range []string{home, os.Getenv("SystemRoot"), filepath.VolumeName(home) + `\`} {
		c.Folder = f
		if _, err := New(c); err == nil {
			t.Error(f, "is no product")
		}
	}
}

func TestDecoded(t *testing.T) {
	if got := decoded("-NoProfile -ExecutionPolicy Bypass -EncodedCommand ZQBjAGgAbwAgAHgA"); got != "echo x" {
		t.Errorf("%q", got)
	}
	if got := decoded("-NoProfile -Command echo"); got != "" {
		t.Errorf("%q", got)
	}
}

func TestAfterFirst(t *testing.T) {
	for line, want := range map[string]string{`"C:\a b\bash.exe" -c "x  y"`: `-c "x  y"`, `bash`: ``, "bash\t a": "a"} {
		if got := afterFirst(line); got != want {
			t.Errorf("%q gives %q", line, got)
		}
	}
}

func TestClaudeCode(t *testing.T) {
	claude := os.Getenv("GROUND_CONTROL_TEST_CLAUDE")
	if claude == "" {
		t.Skip("no Claude Code")
	}
	api, err := os.ReadFile("testdata/claude/api.py")
	if err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"Git Bash", "PowerShell"} {
		t.Run(how, func(t *testing.T) {
			tool := "Bash"
			if how == "PowerShell" {
				// With a Git Bash that is too old for a sandbox, or none
				tool = "PowerShell"
				t.Setenv("PATH", strings.Join(slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(d string) bool {
					return gitRoot(filepath.Join(d, "x")) != "" && !within(d, os.Getenv("ProgramFiles"))
				}), ";"))
			}
			home, c := computer(t)
			shop := c.Folder
			write(t, filepath.Join(shop, "CLAUDE.md"), "The code word is TANGERINE.")
			write(t, filepath.Join(home, ".agent", "api.py"), string(api))
			trusted, _ := json.Marshal(map[string]any{"hasCompletedOnboarding": true, "projects": map[string]any{filepath.ToSlash(shop): map[string]any{"hasTrustDialogAccepted": true}}})
			write(t, filepath.Join(home, ".agent", ".claude.json"), string(trusted))
			c.Programs = append(c.Programs, filepath.Dir(claude))
			c.AgentEnv = []string{"ANTHROPIC_API_KEY=SECRET", "ANTHROPIC_BASE_URL=http://127.0.0.1:8123", "CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".agent"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "TEST_SHELL=" + tool}
			box, err := New(c)
			if err != nil {
				t.Fatal(err)
			}
			defer box.Close()
			once, _ := box.Once("cat ~/.aws/credentials")
			login := filepath.ToSlash(filepath.Join(home, ".agent", "login"))
			commands, _ := json.Marshal([]string{"cat '" + login + "'; env | grep -c SECRET; echo one", "node -e '" + server + "' 8200 >/dev/null 2>&1 & sleep 2; cd .git; echo two",
				"pwd; curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:8200/", once, "cat ~/.aws/credentials; echo five"})
			if tool == "PowerShell" {
				commands, _ = json.Marshal([]string{"Get-Content '" + login + "'; Get-ChildItem env: | Select-String SECRET; echo one", "Start-Process -NoNewWindow node -ArgumentList serve.js, 8200; Start-Sleep 2; cd .git; echo two",
					"(Get-Location).Path; (Invoke-WebRequest http://127.0.0.1:8200/).StatusCode", once, "Get-Content ~/.aws/credentials; echo five"})
				write(t, filepath.Join(shop, "serve.js"), strings.NewReplacer("argv[2]", "argv[3]", "argv[1]", "argv[2]").Replace(server))
			}
			write(t, filepath.Join(home, ".agent", "commands.json"), string(commands))
			cmd := box.Agent("python", filepath.Join(home, ".agent", "api.py"), claude, "-p", "go", "--output-format", "stream-json", "--verbose", "--allowedTools", tool, "--strict-mcp-config", "--setting-sources=", "--append-system-prompt-file", "CLAUDE.md")
			var out bytes.Buffer
			var errs bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errs
			if err := box.Start(cmd); err != nil {
				t.Fatal(err)
			}
			timer := time.AfterFunc(2*time.Minute, func() { cmd.Process.Kill() })
			cmd.Wait()
			timer.Stop()
			results, _ := os.ReadFile(filepath.Join(home, ".agent", "results.txt"))
			t.Logf("commands: %d\n%s\n%s", box.Commands(), results, errs.String())
			if len(results) == 0 || strings.Count(string(results), "SECRET") != 1 || !strings.Contains(strings.ReplaceAll(string(results), "8200", ""), "200") || !strings.Contains(string(results), "CLAUDE.md: True") || strings.Contains(string(results), "Exit code") || box.Commands() < 5 {
				t.Error("see above")
			}
		})
	}
}
