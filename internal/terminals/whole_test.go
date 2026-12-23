package terminals_test

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-ground-control/internal/control"
	"github.com/oknormal/cloudready-ground-control/internal/fake"
	"github.com/oknormal/cloudready-ground-control/internal/journal"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
	"github.com/oknormal/cloudready-ground-control/internal/terminals"
)

// claude starts one in a terminal, connected to this server.
func claude(t *testing.T, program, folder, server, key string) *exec.Cmd {
	t.Helper()
	os.MkdirAll(folder, 0o700)
	cmd := exec.Command(program, "--mcp-config", `{"mcpServers":{"cloudready":{"type":"http","url":"`+server+`/mcp/`+key+`"}}}`, "--", "Listen to my CloudReady")
	cmd.Dir, cmd.Env = folder, append(os.Environ(), "TERMINALS_TEST=yes")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	bufio.NewReader(out).ReadString('\n')
	return cmd
}

// From what CloudReady sends to the end of a program, with real processes and all that is in between.
func TestGroundControlTakesOver(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	program := filepath.Join(home, "claude", "versions", "2.1.357")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	self, _ := os.Executable()
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(program), 0o700)
	if err := os.WriteFile(program, data, 0o700); err != nil {
		t.Fatal(err)
	}
	const mine, outside, others = "0a1b2c3d4e5f60718293a4b5c6d7e8f9", "1a1b2c3d4e5f60718293a4b5c6d7e8f9", "2a1b2c3d4e5f60718293a4b5c6d7e8f9"
	server := fake.NewServer(t)
	old := claude(t, program, filepath.Join(home, "dev", "queue"), server.URL, mine)
	stay := []*exec.Cmd{
		claude(t, program, filepath.Join(home, "elsewhere"), server.URL, outside),
		claude(t, program, filepath.Join(home, "dev", "queue"), "https://other.example", others),
	}

	const credential = "gc_0123456789012345678901234567890123456789012"
	server.Know(credential)
	store := settings.Store{Folder: filepath.Join(home, "settings")}
	store.LogIn(credential)
	if _, err := store.Change(func(s *settings.Settings) error {
		s.Server, s.Folder = server.URL, filepath.Join(home, "dev")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	runner := &fake.Runner{}
	c, err := control.New(control.Config{Version: "0.1.0", Computer: "desk", System: protocol.Linux, Store: store, Journal: journal.Open(store.Log()), Runner: runner,
		Desktop: fake.NewPerson(), Times: fake.Quick, Terminals: func(server string) control.Terminals {
			return (&terminals.Finder{Server: server, Program: func() (string, error) { return program, nil }}).Stranger()
		}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { defer close(over); c.Run(ctx) }()
	quit := func() { stop(); <-over }
	t.Cleanup(quit)

	hello := server.Connected(1)
	if len(hello.Terminals) != 1 { // so nothing of this computer but the one that this test started
		t.Fatalf("%q", hello.Terminals)
	}
	start := protocol.Start{Start: "start_1", Chat: "chat_1", Product: fake.Product, Key: fake.Key, Lasts: 600_000, Takes: hello.Terminals[0]}
	server.Send(start)
	if job := runner.Agent(t, 1).Job; job.Project != old.Dir {
		t.Errorf("it starts in %s", job.Project)
	}
	fake.Eventually(t, "it runs", func() bool { return strings.HasSuffix(server.States("start_1"), "running") })
	server.Send(protocol.End{Start: "start_1"})
	if err := old.Wait(); err == nil {
		t.Error("it ended by itself")
	}
	fake.Eventually(t, "the answer", func() bool {
		for _, m := range server.Got() {
			if m == (protocol.FromComputer)(protocol.Ended{Start: "start_1", How: protocol.Closed}) {
				return true
			}
		}
		return false
	})
	for _, other := range stay {
		if !terminals.Runs(other) {
			t.Error("another one ended")
		}
	}
	quit()
	log, _ := os.ReadFile(store.Log())
	for _, secret := range []string{mine, outside, others, hello.Terminals[0], "mcpServers", "[key]"} { // "[key]" is what the journal makes of one
		if strings.Contains(string(log), secret) {
			t.Errorf("%q is in the log:\n%s", secret, log)
		}
	}
}
