package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Written without a Mac. The first run of it, such as on GitHub, says whether the profile holds.
func TestCommandsOnAMac(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, p := range []string{".ssh/id", ".agent/login", "dev/other/code", "dev/shop/code"} {
		os.MkdirAll(filepath.Dir(filepath.Join(home, p)), 0o755)
		os.WriteFile(filepath.Join(home, p), []byte("SECRET"), 0o644)
	}
	shop := home + "/dev/shop"
	for _, internet := range []Internet{Allow, Never} {
		box, err := New(Config{Dir: home + "/box", Folders: []string{shop}, Internet: internet, Agent: []string{home + "/.agent"}, AgentEnv: []string{"AGENT_KEY=SECRET"},
			Protect: []string{".mcp.json"}, Once: Extra{Read: []string{home + "/.ssh"}}, Helper: helper})
		if err != nil {
			t.Fatal(err)
		}
		agent := box.Agent("/bin/sleep", "60")
		if err := box.Start(agent); err != nil {
			t.Fatal(err)
		}
		run := func(command string) (string, bool) {
			cmd := exec.Command(box.Prefix(), command)
			cmd.Dir, cmd.Env = shop, agent.Env
			stop := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
			defer stop.Stop()
			out, err := cmd.CombinedOutput()
			return string(out), err == nil
		}
		for _, c := range []string{"cat code && echo x > made && echo x > ~/note && cat ~/note", "echo x > $TMPDIR/x", "/usr/bin/python3 -c 'import socket; socket.create_server((\"127.0.0.1\", 0))'"} {
			if out, ok := run(c); !ok {
				t.Errorf("%q failed: %s", c, out)
			}
		}
		for _, c := range []string{"cat " + home + "/.ssh/id", "cat " + home + "/.agent/login", "ls " + home + "/dev/other", "echo x > " + home + "/x", "echo x > .mcp.json",
			"cat " + home + "/box/box.json", "env | grep AGENT_KEY", "open -g http://127.0.0.1:9/", "osascript -e 'tell application \"Finder\" to get name'", "launchctl list", "security list-keychains",
			"cp /usr/bin/open o && ./o -g http://127.0.0.1:9/", "/usr/bin/python3 -c 'import socket; socket.create_server((\"0.0.0.0\", 0))'"} {
			if out, ok := run(c); ok {
				t.Errorf("%q worked: %s", c, out)
			}
		}
		if _, ok := run("curl -sS -m 10 -o /dev/null https://example.com"); ok != (internet == Allow) {
			t.Error("the internet works:", ok)
		}
		text, _ := box.Once("cat " + home + "/.ssh/id")
		if out, _ := run(text); !strings.Contains(out, "SECRET") {
			t.Error("the command that was allowed once:", out)
		}
		if out, ok := run(text); ok {
			t.Error("it ran twice:", out)
		}
		if err := box.Close(); err != nil {
			t.Error(err)
		}
		agent.Wait()
	}
}
