package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lend gives the text for one command with the login for AWS.
func lend(t *testing.T, a *agent, command, folder string) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	text, err := a.box.Lend(command, folder, []string{home + "/.aws"})
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// until waits for something that another program does.
func until(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !is(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not in 10 seconds: ", what)
		}
	}
}

// goesOn says whether a file goes on changing.
func goesOn(t *testing.T, p string) bool {
	t.Helper()
	before, _ := os.ReadFile(p)
	time.Sleep(400 * time.Millisecond)
	after, _ := os.ReadFile(p)
	return string(before) != string(after)
}

func TestLoginForOneCommand(t *testing.T) {
	home, c := computer(t)
	os.MkdirAll(c.Folder+"/infra", 0o755)
	a := start(t, c)
	other := c
	other.Dir = filepath.Join(home, ".local/state/cloudready-outpost/other")
	b := start(t, other) // Another agent of the same product
	login := home + "/.aws/credentials"
	closed := func(when string) {
		t.Helper()
		for name, one := range map[string]*agent{"the agent": a, "another agent": b} {
			for _, how := range []string{"command", "agent"} {
				if got, ok := one.do(how, args(how, "cat|"+login)); ok || strings.Contains(got, "SECRET") {
					t.Errorf("%s: a %s of %s read the login: %s", when, how, name, got)
				}
				if got, _ := one.do(how, args(how, "grep|-rs|AWSLOGIN|/proc/self/mountinfo|"+home+"|/run|/tmp|"+c.Dir)); strings.Contains(got, "AWSLOGIN") {
					t.Errorf("%s: a %s of %s found %s", when, how, name, got)
				}
			}
		}
	}
	write(t, login, "SECRET AWSLOGIN") // It wasn't there when the agent started
	closed("before")

	// As Claude Code wraps it
	text := lend(t, a, "pwd; cat ~/.aws/credentials; echo x > made; echo 1>&2 problem; exit 7", c.Folder+"/infra")
	closed("after it was allowed, and before it runs")
	got, ok := a.run("shopt -u extglob && eval '" + text + "' \\< /dev/null && pwd -P >| /tmp/cwd")
	if want := c.Folder + "/infra\nSECRET AWSLOGINproblem"; ok || got != want {
		t.Errorf("the allowed command gave %q and not %q", got, want)
	}
	if got := a.works("cd /tmp; " + lend(t, a, "test -e made && echo ends well", c.Folder+"/infra")); got != "ends well" {
		t.Error(got)
	}
	closed("after it")
	if got, ok := a.run(text); ok || !strings.Contains(got, "was allowed once") {
		t.Error("a second time:", got)
	}
	// Two at once: only one of them runs
	a.works("rm -f " + c.Folder + "/count")
	text = strings.Split(lend(t, a, "echo . >> count; sleep 1", c.Folder), "\n")[0]
	a.run("bash -c '" + text + "' & bash -c '" + text + "'; wait")
	if data, _ := os.ReadFile(c.Folder + "/count"); string(data) != ".\n" {
		t.Errorf("it ran %q times", data)
	}

	// The agent puts another command, another folder and other variables in its place
	text = strings.Split(lend(t, a, "echo allowed $EXTRA; pwd", c.Folder), "\n")[0]
	if got := a.works("cd /tmp; export EXTRA=other PATH=/tmp; " + text + "; cat ~/.aws/credentials"); got != "allowed\n"+c.Folder {
		t.Error("it ran", got)
	}
	// For reading only, and nothing else of the person or of the agent
	a.works("echo x > /tmp/of-the-agent; echo x > ~/of-the-agent")
	for _, no := range []string{"echo x > ~/.aws/credentials", "echo x > ~/.aws/new", "mv ~/.aws ~/x", "umount ~/.aws", "test -e /tmp/of-the-agent", "test -e ~/of-the-agent", "cat ~/.ssh/id", "cat ~/.agent/login", "ls ~/dev/other",
		"ls " + c.Dir, "env | grep SECRET", "read -t 5 line", "echo x > .git/hooks/post-commit", "echo x >> .git/config", "ls " + lendWay} {
		a.fails(lend(t, a, no, c.Folder))
	}
	if data, _ := os.ReadFile(login); string(data) != "SECRET AWSLOGIN" {
		t.Errorf("the login is %q now", data)
	}
	a.works("test -e /tmp/of-the-agent && test ! -e /run/cloudready-outpost-lend")
	a.fails(lend(t, a, "kill -9 -1; exit 3", c.Folder))

	// Nobody can use it while it runs either, and what it started ends with it
	left := c.Folder + "/left"
	loop := "while cat ~/.aws/credentials > /dev/null; do date +%s%N > left; sleep 0.05; done"
	text = lend(t, a, "(setsid bash -c '"+loop+"' >/dev/null 2>&1 &) ; nohup bash -c '"+loop+"' >/dev/null 2>&1 & until test -e go; do sleep 0.05; done; echo ended", c.Folder)
	background(a, text)
	until(t, "the command runs", func() bool { return exists(left) })
	closed("while it runs")
	if !goesOn(t, left) {
		t.Error("what it started doesn't run")
	}
	write(t, c.Folder+"/go", "")
	until(t, "the command ended", func() bool { data, _ := os.ReadFile(c.Folder + "/out"); return string(data) == "ended\n" })
	if goesOn(t, left) {
		t.Error("something that it started goes on")
	}
	closed("after a longer one")
	if all, _ := filepath.Glob(c.Dir + "-*"); len(all) > 0 {
		t.Error("left:", all)
	}

	// The agent stops it, as after a timeout
	os.Remove(left)
	text = lend(t, a, "echo $$; "+loop, c.Folder)
	pid := background(a, text)
	until(t, "the command runs", func() bool { return exists(left) })
	if got, ok := a.do("agent", "kill|-9|"+pid); !ok {
		t.Error(got)
	}
	until(t, "it ends when the agent stops it", func() bool { return !goesOn(t, left) })
	until(t, "its folder is gone", func() bool { all, _ := filepath.Glob(c.Dir + "-*"); return len(all) == 0 })

	// And it ends with the agent
	os.Remove(left)
	background(a, lend(t, a, loop, c.Folder))
	until(t, "the command runs", func() bool { return exists(left) })
	if err := a.box.Close(); err != nil {
		t.Error(err)
	}
	if goesOn(t, left) {
		t.Error("it goes on without the agent")
	}
	if all, _ := filepath.Glob(c.Dir + "*"); len(all) > 0 {
		t.Error("left:", all)
	}
}

// background starts a command as an agent does that goes on meanwhile, with its output in a file.
func background(a *agent, text string) (pid string) {
	a.t.Helper()
	pid, ok := a.do("agent", "python3|-c|import subprocess, sys; print(subprocess.Popen(['bash', '-c', sys.argv[1]], stdout=open('out', 'w'), stderr=subprocess.STDOUT, start_new_session=True).pid)|"+text)
	if !ok {
		a.t.Fatal(pid)
	}
	return pid
}

func TestLoginOnlyInItsFolder(t *testing.T) {
	home, c := computer(t)
	os.MkdirAll(c.Folder+"/infra", 0o755)
	os.Symlink(home+"/dev/other", c.Folder+"/away")
	a := start(t, c)
	aws := []string{home + "/.aws"}
	for _, folder := range []string{home, home + "/dev/other", c.Folder + "/away", c.Folder + "/none", "/"} {
		if text, err := a.box.Lend("true", folder, aws); err == nil {
			t.Errorf("in %s: %s", folder, text)
		}
	}
	if _, err := a.box.Lend("true", c.Folder, nil); err == nil {
		t.Error("without a login")
	}
	// The agent puts something else where the folder was
	for _, to := range []string{home + "/dev/other", c.Folder + "/.git"} {
		text := lend(t, a, "cat code ~/.aws/credentials", c.Folder+"/infra")
		a.works("mv " + c.Folder + "/infra " + c.Folder + "/was && ln -s " + to + " " + c.Folder + "/infra")
		if got, ok := a.run(text); ok || strings.Contains(got, "SECRET") {
			t.Error("in another folder:", got)
		}
		a.works("rm " + c.Folder + "/infra && mv " + c.Folder + "/was " + c.Folder + "/infra")
	}
	// The settings of Outpost and the login of the agent are never open
	os.MkdirAll(home+"/.config/cloudready-outpost", 0o700)
	for _, p := range []string{home + "/.agent/login", home + "/.config", home + "/.config/cloudready-outpost", c.Dir, home, home + "/none"} {
		if text, err := a.box.Lend("true", c.Folder, []string{p}); err == nil {
			t.Errorf("%s: %s", p, text)
		}
	}
	// Later than a minute
	text := lend(t, a, "echo ran", c.Folder)
	l := a.box.(*box).lender
	l.mu.Lock()
	for name, g := range l.lent {
		g.Until = time.Now().Add(-time.Second)
		l.lent[name] = g
	}
	l.mu.Unlock()
	if got, ok := a.run(text); ok || !strings.Contains(got, "too late") {
		t.Error("too late:", got)
	}
	// Repositories that are gone or new since the start don't get in the way
	a.works("git init -q new && rm -rf infra")
	a.works(lend(t, a, "cat ~/.aws/credentials", c.Folder))
}

// A command with a login has the same way out as the others.
func TestLoginAndTheFilter(t *testing.T) {
	_, c := computer(t)
	refused := listed(&c, nil, "http://localhost:1")
	a := start(t, c)
	for i := range 2 { // The filter goes on after the first
		if got := a.works(lend(t, a, fmt.Sprintf("cat ~/.aws/credentials; curl -sS -m 5 http://evil%d.example/", i), c.Folder)); !strings.Contains(got, "SECRET") || !strings.Contains(got, fmt.Sprintf("evil%d.example isn't on the list", i)) {
			t.Error(got)
		}
		if got := a.works(fmt.Sprintf("curl -sS -m 5 http://still%d.example/", i)); !strings.Contains(got, "isn't on the list") {
			t.Error("the filter of the agent:", got)
		}
	}
	a.fails(lend(t, a, "curl --noproxy '*' -sS -m 2 http://1.1.1.1", c.Folder))
	if got := strings.Join(refused(), "\n"); !strings.Contains(got, "evil1.example") {
		t.Error("told:", got)
	}
}

// Where a login is copied, which is on a Mac.
func TestCopiesOfALogin(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	write(t, home+"/dotfiles/aws/config", "config")
	write(t, home+"/dotfiles/other", "SECRET")
	write(t, home+"/.aws/sso/cache/token", "token")
	os.Symlink(home+"/dotfiles/aws/config", home+"/.aws/config")
	os.Symlink(home+"/dotfiles/other", home+"/.aws/other")
	os.Symlink(home+"/.aws", home+"/.aws/again")
	write(t, home+"/.kube/config", "SECRET")
	b := &box{inside: inside{Dir: t.TempDir(), Home: home}}
	if err := b.bring([]string{home + "/.aws", home + "/dotfiles/aws/config"}); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{".aws/config": "config", ".aws/sso/cache/token": "token", ".aws/other": "", ".kube/config": ""} {
		if data, _ := os.ReadFile(b.Dir + "/home/" + p); string(data) != want {
			t.Errorf("%s has %q", p, data)
		}
	}
	if exists(b.Dir + "/home/.aws/again") {
		t.Error("a folder went into itself")
	}
	if info, err := os.Lstat(b.Dir + "/home/.aws/config"); err != nil || info.Mode() != 0o400 {
		t.Error(info, err)
	}
	if err := remove(b.Dir); err != nil {
		t.Error(err)
	}
}
