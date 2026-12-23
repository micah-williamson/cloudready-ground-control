package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
	os.MkdirAll(home+"/dot", 0o755)
	os.WriteFile(home+"/dot/npmrc", []byte("LINKED"), 0o644)
	os.WriteFile(home+"/dot/other", []byte("SECRET"), 0o644)
	os.Symlink(home+"/dot/npmrc", home+"/.npmrc")
	for _, internet := range []Internet{Allow, Never} {
		box, err := New(Config{Dir: home + "/box", Folders: []string{shop}, Internet: internet, Agent: []string{home + "/.agent"}, AgentEnv: []string{"AGENT_KEY=SECRET"},
			Protect: []string{".mcp.json", ".claude/settings.json"}, Open: Extra{Read: []string{home + "/.npmrc"}}, Once: Extra{Read: []string{home + "/.ssh"}}, Helper: helper})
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
		for _, c := range []string{"grep LINKED ~/.npmrc && grep LINKED " + home + "/.npmrc", "cat code && echo x > made && echo x > ~/note && cat ~/note", "echo x > $TMPDIR/x", "/usr/bin/python3 -c 'import socket; socket.create_server((\"127.0.0.1\", 0))'"} {
			if out, ok := run(c); !ok {
				t.Errorf("%q failed: %s", c, out)
			}
		}
		for _, c := range []string{"cat " + home + "/.ssh/id", "cat " + home + "/.agent/login", "ls " + home + "/dev/other", "cat " + home + "/dot/other", "echo x > " + home + "/x", "echo x > .mcp.json", "echo x > .MCP.json", "echo x > m && mv m .mcp.json", "ln -s code .mcp.json",
			"mkdir .claude", "mkdir c && echo x > c/settings.json && mv c .claude", "mv c .Claude",
			"cat " + home + "/box/box.json", "env | grep AGENT_KEY", "open -g http://127.0.0.1:9/", "osascript -e 'tell application \"Finder\" to get name'", "launchctl list", "security list-keychains",
			"cp /usr/bin/open o && ./o -g http://127.0.0.1:9/"} {
			if out, ok := run(c); ok {
				t.Errorf("%q worked: %s", c, out)
			}
		}
		// Seatbelt can't tell this from 127.0.0.1. When this fails, it can: then close it, and change Limits and README.md
		if out, ok := run("/usr/bin/python3 -c 'import socket; socket.create_server((\"0.0.0.0\", 0))'"); ok != box.Limits().ServersShared {
			t.Errorf("a server on all addresses: %v %s", ok, out)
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
