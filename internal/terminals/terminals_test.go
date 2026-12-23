package terminals

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/protocol"
)

// The test is also the Claude Code that it looks for: as a copy of itself, at a path like the real one, with a command line like the real one.
func TestMain(m *testing.M) {
	switch os.Getenv("TERMINALS_TEST") {
	case "":
		os.Exit(m.Run())
	case "deaf":
		signal.Ignore(syscall.SIGTERM)
	case "parent":
		child := exec.Command(os.Args[0], os.Args[1:]...)
		child.Env = append(os.Environ(), "TERMINALS_TEST=child")
		child.Stdin = os.Stdin // so that it ends with the test
		child.Stdout = os.Stdout
		if child.Start() != nil {
			os.Exit(1)
		}
		child.Wait()
		os.Exit(0)
	}
	fmt.Println("ready")
	io.Copy(io.Discard, os.Stdin) // the test has the other end, so nothing of it stays behind
}

// world has a folder for the versions of Claude Code, and a CloudReady that no other program on this computer is connected to.
type world struct {
	t       *testing.T
	home    string
	server  string
	f       *Finder
	started []int
}

const installed = "2.1.357"

func set(t *testing.T) *world {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, home: home, server: "https://" + strings.ToLower(rand.Text()) + ".example"}
	w.f = &Finder{Server: w.server, Program: func() (string, error) { return w.version(installed), nil }, self: -1, patience: 5 * time.Second}
	w.version(installed)
	return w
}

// version makes a Claude Code of this version.
func (w *world) version(number string) string {
	return w.program(filepath.Join("claude", "versions", number))
}

// program makes a copy, and not a link: that would be another name for the same program.
func (w *world) program(name string) string {
	w.t.Helper()
	path := filepath.Join(w.home, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	self, err := os.Executable()
	if err != nil {
		w.t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	data, err := os.ReadFile(self)
	if err == nil {
		err = os.WriteFile(path, data, 0o700)
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return path
}

func key() string { return strings.ToLower(rand.Text() + rand.Text())[:32] }

func hashOf(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// command is what the page gives people, for an address.
func command(address string) []string {
	return []string{"--effort", "low", "--mcp-config", `{"mcpServers":{"cloudready":{"type":"http","url":"` + address + `","timeout":3600000,"alwaysLoad":true}}}`,
		"--agents", `{"thinking-agent":{"model":"opus"}}`, "--allowedTools", "mcp__cloudready", "--", "Listen to my CloudReady"}
}

// start runs a program in a folder of its own, and gives its number and the folder.
func (w *world) start(program, how string, arguments ...string) (*exec.Cmd, string) {
	w.t.Helper()
	folder := filepath.Join(w.home, "dev", strings.ToLower(rand.Text()[:6]))
	os.MkdirAll(folder, 0o700)
	cmd := exec.Command(program, arguments...)
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), "TERMINALS_TEST="+how)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.started = append(w.started, cmd.Process.Pid)
	w.t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "ready" {
		w.t.Fatalf("it said %q", line)
	}
	return cmd, folder
}

// look also makes sure that nothing is on the list that this test didn't start. Before each test that ends something, this has to be so.
func (w *world) look() []Terminal {
	w.t.Helper()
	found, err := w.f.Look(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	for _, t := range found {
		if !slices.Contains(w.started, t.process.pid) {
			w.t.Fatal("it found a program that isn't of this test")
		}
	}
	return found
}

func (w *world) ends(t Terminal, want protocol.How) error {
	w.t.Helper()
	how, err := w.f.End(context.Background(), t)
	if how != want || (err == nil) != (want != protocol.NotClosed) {
		w.t.Fatalf("%s, %v", how, err)
	}
	return err
}

func TestFindsAndEnds(t *testing.T) {
	w := set(t)
	if found := w.look(); len(found) != 0 {
		t.Fatalf("%d are there before the first", len(found))
	}
	one, two := key(), key()+"abcdefgh"
	first, folder := w.start(w.version(installed), "yes", command(w.server+"/mcp/"+one)...)
	older := w.version("2.1.340")
	if runtime.GOOS == "windows" { // where an update gives the file of the version that runs another name
		older = w.version(installed)
	}
	second, _ := w.start(older, "yes", append([]string{"--mcp-config=" + command(w.server + "/mcp/" + two)[3]}, "--effort", "low")...)
	if runtime.GOOS == "windows" {
		if err := os.Rename(older, older+".old.1766485800000"); err != nil {
			t.Fatal(err)
		}
		w.version(installed)
	}
	found := w.look()
	if len(found) != 2 {
		t.Fatalf("%d were found", len(found))
	}
	if found[0].Hash != hashOf(one) {
		slices.Reverse(found)
	}
	if found[0].Hash != hashOf(one) || found[1].Hash != hashOf(two) || found[0].Folder != folder || found[0].process.pid != first.Process.Pid {
		t.Errorf("%+v", found)
	}
	if runtime.GOOS != "windows" { // where the file of a program that runs can't be deleted
		os.Remove(older)
		if len(w.look()) != 2 {
			t.Error("one whose file is gone wasn't found")
		}
	}

	w.ends(found[0], protocol.Closed)
	if Runs(first) || !Runs(second) {
		t.Fatal("the wrong one ended")
	}
	w.ends(found[0], protocol.Gone)
	if now := w.look(); len(now) != 1 || now[0] != found[1] {
		t.Errorf("%+v", now)
	}
}

func TestOnlyClaudeCodeWithAKeyForThisServer(t *testing.T) {
	w := set(t)
	k := key()
	right := w.server + "/mcp/" + k
	claude := w.version(installed)
	for why, arguments := range map[string][]string{
		"another server":            command("https://other.example/mcp/" + k),
		"a longer name":             command(w.server + ".evil.example/mcp/" + k),
		"another scheme":            command(strings.Replace(right, "https", "http", 1)),
		"another port":              command(w.server + ":8443/mcp/" + k),
		"more after the key":        command(right + "/more"),
		"a question after the key":  command(right + "?a=b"),
		"a key that doesn't fit":    command(w.server + "/mcp/" + strings.ToUpper(k)),
		"a short key":               command(w.server + "/mcp/" + k[:31]),
		"another path":              command(w.server + "/other/" + k),
		"two keys":                  append(command(right)[:4], command(w.server + "/mcp/" + key())[2:]...),
		"only in what is said":      {"--", "--mcp-config", command(right)[3]},
		"in another option":         {"--append-system-prompt", command(right)[3]},
		"without the option":        {right},
		"the name of a file":        {"--mcp-config", "mcp.json"},
		"something else than words": {"--mcp-config", `{"mcpServers":{"a":{"url":["` + right + `"]}}}`},
	} {
		w.start(claude, "yes", arguments...)
		if found := w.look(); len(found) != 0 {
			t.Errorf("%s: found", why)
		}
	}
	for _, name := range []string{"claude/other/" + installed, "claude/versions/latest", "bin/bash", "bin/claude"} {
		w.start(w.program(name), "yes", command(right)...)
		if found := w.look(); len(found) != 0 {
			t.Errorf("the program %s: found", name)
		}
	}
	w.start(claude, "yes", command(right)...)
	if found := w.look(); len(found) != 1 || found[0].Hash != hashOf(k) {
		t.Errorf("%+v", found)
	}
	w.f.Server = ""
	if found := w.look(); len(found) != 0 {
		t.Error("without a server: found")
	}
}

func TestTwoWithOneKey(t *testing.T) {
	w := set(t)
	k := key()
	// One that started the other: the first counts, and the test can't know the number of the second.
	parent, _ := w.start(w.version(installed), "parent", command(w.server+"/mcp/"+k)...)
	found := w.look()
	if len(found) != 1 || found[0].process.pid != parent.Process.Pid {
		t.Fatalf("%+v", found)
	}
	// One more next to them: nobody can say which of them is connected.
	other, _ := w.start(w.version(installed), "yes", command(w.server+"/mcp/"+k)...)
	if now := w.look(); len(now) != 0 {
		t.Errorf("%+v", now)
	}
	w.ends(found[0], protocol.NotClosed)
	if !Runs(parent) || !Runs(other) {
		t.Error("one of them ended")
	}
}

func TestNotTheOneThatItWas(t *testing.T) {
	w := set(t)
	k := key()
	cmd, _ := w.start(w.version(installed), "yes", command(w.server+"/mcp/"+k)...)
	found := w.look()
	if len(found) != 1 {
		t.Fatalf("%+v", found)
	}
	// The number is the same, and the process that had it is gone.
	before := found[0]
	before.process.started--
	w.ends(before, protocol.Gone)
	// One that Look never gave, as it would be if somebody else chose it.
	for _, made := range []Terminal{{}, {Hash: hashOf(k)}, {Hash: hashOf("other"), process: found[0].process}, {Hash: hashOf(k), process: identity{pid: 1}}} {
		if how, _ := w.f.End(context.Background(), made); how == protocol.Closed {
			t.Errorf("%+v: %s", made, how)
		}
	}
	// It isn't Claude Code any more.
	w.f.Program = func() (string, error) { return w.program("elsewhere/claude"), nil }
	w.ends(found[0], protocol.NotClosed)
	w.f.Program = func() (string, error) { return "", errors.New("Claude Code isn't installed") }
	w.ends(found[0], protocol.NotClosed)
	w.f.Program = func() (string, error) { return w.version(installed), nil }
	// Another CloudReady.
	w.f.Server = "https://other.example"
	w.ends(found[0], protocol.NotClosed)
	if !Runs(cmd) {
		t.Fatal("it ended")
	}
	w.f.Server = w.server
	w.ends(found[0], protocol.Closed)
}

func TestOneThatDoesNotEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process can't refuse to be closed there")
	}
	w := set(t)
	w.f.patience = 300 * time.Millisecond
	k := key()
	cmd, _ := w.start(w.version(installed), "deaf", command(w.server+"/mcp/"+k)...)
	found := w.look()
	if len(found) != 1 {
		t.Fatalf("%+v", found)
	}
	if err := w.ends(found[0], protocol.NotClosed); !strings.Contains(err.Error(), "still there") || strings.Contains(err.Error(), k) {
		t.Error(err)
	}
	if !Runs(cmd) {
		t.Error("it was forced to end")
	}
}

func TestItsOwnAreNeverFound(t *testing.T) {
	w := set(t)
	k := key()
	w.start(w.version(installed), "yes", command(w.server+"/mcp/"+k)...)
	if len(w.look()) != 1 {
		t.Fatal("not found")
	}
	w.f.self = 0 // this test, which started it
	if found := w.look(); len(found) != 0 {
		t.Errorf("below Ground Control: %+v", found)
	}
	w.f.self = w.started[0]
	if found := w.look(); len(found) != 0 {
		t.Errorf("itself: %+v", found)
	}
	tree := family([]process{{identity{1, 0}, 0}, {identity{20, 5}, 1}, {identity{30, 7}, 20}, {identity{40, 3}, 30}})
	if !tree.above(20, 30) || !tree.above(1, 30) || tree.above(30, 20) || tree.above(30, 40) {
		t.Error("the family is wrong, or has one that is younger than its child")
	}
}

func TestClaudeCodeOfNode(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(home, "lib", "node_modules", "@anthropic-ai", "claude-code", "cli.js")
	other := filepath.Join(home, "server.js")
	for _, path := range []string{script, other} {
		os.MkdirAll(filepath.Dir(path), 0o700)
		os.WriteFile(path, nil, 0o600)
	}
	link := filepath.Join(home, "claude")
	if os.Symlink(script, link) != nil {
		link = script
	}
	for _, yes := range [][]string{{"node", script}, {"node", "--no-warnings", link, "--effort", "low"}} {
		if !runsClaude(yes, "/usr/bin/other") {
			t.Errorf("%v isn't", yes)
		}
	}
	for _, no := range [][]string{nil, {"node"}, {"node", other, script}, {"node", "cli.js"}, {"node", script + ".js"}, {"node", "-e", "1"}} {
		if runsClaude(no, "/usr/bin/other") {
			t.Errorf("%v is", no)
		}
	}
	if !isNode("/usr/bin/node") || !isNode("/x/node.exe") || isNode("/usr/bin/nodemon") {
		t.Error("Node.js isn't known by its name")
	}
	if !runsClaude([]string{"node", other}, other) {
		t.Error("the installed one isn't, by another name")
	}
}

func TestAnotherVersion(t *testing.T) {
	at := "/home/sam/.local/share/claude/versions/2.1.357"
	for path, want := range map[string]bool{
		"/home/sam/.local/share/claude/versions/2.1.9":           true,
		"/home/sam/.local/share/claude/versions/2.2.0-beta.1":    true,
		"/home/sam/.local/share/claude/versions/latest":          false,
		"/home/sam/.local/share/claude/versions/2.1.9/claude":    false,
		"/home/tom/.local/share/claude/versions/2.1.9":           false,
		"/home/sam/.local/share/another/versions/2.1.9":          false,
		"/home/sam/.local/share/claude/versions/../../2.1.9":     false,
		"/home/sam/.local/share/claude/versions/2.1.9 (deleted)": false,
	} {
		if anotherVersion(path, at) != want {
			t.Errorf("%s: %v", path, !want)
		}
	}
	if !anotherVersion("/opt/homebrew/Caskroom/claude-code/2.1.9/claude", "/opt/homebrew/Caskroom/claude-code/2.1.357/claude") {
		t.Error("the one of Homebrew isn't")
	}
}

func TestWhatMacOSSays(t *testing.T) {
	data := "\x03\x00\x00\x00/opt/bin/claude\x00\x00\x00\x00claude\x00\x00--effort\x00SECRET=1\x00"
	arguments, err := argumentsIn([]byte(data))
	program, _ := programIn([]byte(data))
	if err != nil || program != "/opt/bin/claude" || !slices.Equal(arguments, []string{"claude", "", "--effort"}) {
		t.Errorf("%q %q %v", program, arguments, err)
	}
	for _, broken := range []string{"", "\x01\x00\x00", "\x01\x00\x00\x00/a", "\x09\x00\x00\x00/a\x00a\x00", "\xff\xff\xff\xff/a\x00a\x00", "\x02\x00\x00\x00/a\x00SECRET\x00SECRET"} {
		if _, err := argumentsIn([]byte(broken)); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: %v", broken, err)
		}
	}
	if folder, err := folderIn("p4711\nfcwd\nn/Users/sam/dev/a b\n"); err != nil || folder != "/Users/sam/dev/a b" {
		t.Error(folder, err)
	}
	if _, err := folderIn("p4711\nfcwd\n"); err == nil {
		t.Error("a folder out of nothing")
	}
}

func TestWhichOnesAreBlocked(t *testing.T) {
	w := set(t)
	one, other := key(), key()
	alone, _ := w.start(w.version(installed), "yes", command(w.server+"/mcp/"+one)...)
	above, _ := w.start(w.version(installed), "parent", command(w.server+"/mcp/"+other)...)
	child := 0
	for end := time.Now().Add(5 * time.Second); child == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		all, err := processes()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range all {
			if p.parent == above.Process.Pid {
				child = p.pid
			}
		}
	}
	waits := map[int]protocol.Waits{}
	w.f.States = func(context.Context) (map[int]protocol.Waits, error) { return waits, nil }
	is := func(want ...protocol.BlockedTerminal) {
		t.Helper()
		slices.SortFunc(want, func(a, b protocol.BlockedTerminal) int { return strings.Compare(a.Terminal, b.Terminal) })
		w.look()
		if got, err := w.f.Blocked(t.Context()); err != nil || !slices.Equal(got, want) {
			t.Errorf("%v, %v", got, err)
		}
	}
	is()
	waits[os.Getpid()] = protocol.WaitsInput // one that isn't connected to this CloudReady
	is()
	waits[alone.Process.Pid] = protocol.WaitsPermission
	waits[child] = protocol.WaitsDialog // Claude Code can be below the program with the same command line that started it
	is(protocol.BlockedTerminal{Terminal: hashOf(one), Waits: protocol.WaitsPermission}, protocol.BlockedTerminal{Terminal: hashOf(other), Waits: protocol.WaitsDialog})
	w.f.States = func(context.Context) (map[int]protocol.Waits, error) { return nil, errors.New("no") }
	if got, err := w.f.Blocked(t.Context()); err == nil || got != nil {
		t.Error(got)
	}
}
