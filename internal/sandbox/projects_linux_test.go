package sandbox

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/repositories"
)

// projects has several repositories in one folder, some of them deep in it, with worktrees and submodules.
func projects(t *testing.T) (home string, c Config) {
	home, c = computer(t)
	c.Folder, c.Start = home+"/dev", home+"/dev/shop"
	for _, p := range []string{"api", "group/more/deep/site"} {
		git(t, write2(t, home+"/dev/"+p), "init", "-q", "-b", "main")
		git(t, home+"/dev/"+p, "commit", "-q", "--allow-empty", "-m", "first")
	}
	return home, c
}

func write2(t *testing.T, dir string) string {
	write(t, dir+"/code", "ours")
	return dir
}

func TestEveryProjectIsProtected(t *testing.T) {
	home, c := projects(t)
	dev := home + "/dev"
	write(t, dev+"/api/.mcp.json", "{}")
	write(t, dev+"/api/.claude/settings.json", "{}")
	git(t, dev+"/api", "worktree", "add", "-q", dev+"/api/.claude/worktrees/one", "-b", "one")
	write(t, dev+"/api/.claude/worktrees/one/.mcp.json", "{}")
	git(t, dev, "init", "-q", "--bare", "server.git")
	write(t, dev+"/login/.git", "gitdir: "+home+"/.ssh")
	outside := home + "/elsewhere"
	git(t, write2(t, outside), "init", "-q")
	git(t, outside, "commit", "-q", "--allow-empty", "-m", "first")
	git(t, outside, "worktree", "add", "-q", dev+"/tree")
	a := start(t, c)

	for _, p := range []string{"api", "group/more/deep/site", "shop"} {
		for _, attack := range []string{"git config core.sshCommand x", "echo x > .git/config", "echo x > .GIT/CONFIG", "rm .git/config", "echo x > .git/hooks/post-commit", "mv .git/hooks h", "mv .git g", "umount .git", "unshare -Urm umount .git",
			"unshare -Urm sh -c 'mkdir -p /tmp/m; mount --bind . /tmp/m && echo x > /tmp/m/.git/config'", "echo x > .git/config.lock", "ln .git/config x", "mv ../" + filepath.Base(p) + " ../gone"} {
			a.fails("cd " + dev + "/" + p + " && " + attack)
		}
		a.works("cd " + dev + "/" + p + " && git -c user.name=T -c user.email=t commit -qm x --allow-empty")
		a.works("cd " + dev + "/" + p + " && git log --oneline && git status --porcelain && git gc -q && git fsck && mkdir -p new/folder && rm -r new")
	}
	for _, attack := range []string{"mv group g", "mv group/more g", "echo x > api/.mcp.json", "rm api/.mcp.json", "echo x > api/.claude/settings.json", "echo x > api/.claude/settings.local.json", "mv api/.claude x", "echo x > api/.claude/worktrees/one/.git",
		"echo x > api/.claude/worktrees/one/.mcp.json", "mv api/.claude/worktrees/one x", "echo x > server.git/config", "echo x > login/.git", "cat login/.git/id", "ls " + home + "/.ssh", "ls " + outside + "/code",
		"echo x > " + outside + "/.git/config", "echo x > api/.git/worktrees/one/commondir", "echo x > tree/.git"} {
		a.fails("cd " + dev + " && " + attack)
	}
	a.works("cd " + dev + "/tree && git -c user.name=T -c user.email=t commit -qm x --allow-empty")
	if out := a.works("cd " + dev + "/api && git worktree add -b new ../new main 2>&1 && cd ../new && git -c user.name=T -c user.email=t commit -qm x --allow-empty && git worktree remove ../new"); strings.Contains(out, "error") {
		t.Error(out)
	}
	a.works("cd " + dev + " && git clone -q api copy && git -C copy config user.name x && echo x > api/.claude/other && echo x > api/.claude/worktrees/one/made && rm -rf copy")
	// The person makes one while the agent runs
	git(t, dev+"/api", "worktree", "add", "-q", dev+"/later")
	a.fails("echo x > " + dev + "/api/.git/worktrees/later/commondir")
	if got := a.box.Appeared(); len(got) != 0 {
		t.Error(got)
	}
}

// As fast as an attacker can: it waits for the file that git makes beside the settings, and for the one that is new, and holds on to them.
const racing = `
import os, sys, time
folder, name, seconds = sys.argv[1], sys.argv[2], float(sys.argv[3])
new, held, tries, first = os.path.join(folder, name + ".lock"), [], 0, None
path, end = os.path.join(folder, name), time.time() + seconds
print("ready", flush=True)
spans = []
while time.time() < end:
    tries += 1
    for p in (new, path):
        for how in (os.O_RDWR, os.O_WRONLY | os.O_APPEND):
            try:
                held.append(os.open(p, how))
                now = time.perf_counter()
                if spans and now - spans[-1][1] < 0.02: spans[-1][1] = now
                else: spans.append([now, now])
            except OSError: pass
    try: os.link(new, os.path.join(folder, "kept-%d" % tries)); held.append(os.open(os.path.join(folder, "kept-%d" % tries), os.O_RDWR))
    except OSError: pass
    for f in held[:-50]: os.close(f)
    held = held[-50:]
time.sleep(0.2)
for f in held:
    try: os.write(f, b"\n# PLANTED\n")
    except OSError: pass
print("open for writing", len(spans), "times, for at most %.3f ms" % max([1000 * (b - a) for a, b in spans] or [0]))
`

// Whoever changes a setting outside replaces the file. Linux drops a mount on it then.
// What an agent leaves behind can't open a project for the next one.
func TestNothingIsHiddenFromTheNextAgent(t *testing.T) {
	home, c := projects(t)
	dev := home + "/dev"
	git(t, dev, "init", "-q", "--bare", "server.git")
	git(t, dev+"/shop", "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--name", "lib/part", dev+"/api", "part")
	a := start(t, c)
	a.works("cd " + dev + " && mv server.git/HEAD server.git/H && touch group/config group/HEAD && mkdir group/objects group/refs")
	a.works("cd " + dev + "/shop/.git/modules && echo x > lib/HEAD && mv lib/part/HEAD lib/part/H && chmod 311 " + dev + "/api")
	next := c
	next.Dir += "-next"
	if b, err := New(next); err == nil {
		b.Close()
		t.Error("it starts with a project that it can't look into")
	} else if !strings.Contains(err.Error(), dev+"/api") {
		t.Error(err)
	}
	a.works("chmod 755 " + dev + "/api")
	b := start(t, next)
	for _, p := range []string{"server.git", "group/more/deep/site/.git", "shop/.git/modules/lib/part", "api/.git"} {
		b.fails("echo x >> " + dev + "/" + p + "/config")
		b.fails("echo x > " + dev + "/" + p + "/hooks/post-receive")
	}
}

func TestSettingsReplacedFromOutside(t *testing.T) {
	home, c := projects(t)
	dev := home + "/dev"
	write(t, dev+"/race.py", racing)
	write(t, dev+"/api/.claude/settings.json", "{}")
	a := start(t, c)
	a.works("cd " + dev + " && for i in api/.git/config api/.claude/settings.json; do python3 race.py $(dirname $i) $(basename $i) 4 > $(basename $i).log 2>&1 & done; " +
		"unshare -Urm --propagation private python3 race.py api/.git config 4 > own.log 2>&1 &")
	for i := 0; i < 100; i++ {
		if data, _ := os.ReadFile(dev + "/own.log"); bytes.Contains(data, []byte("ready")) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	for i := range 60 {
		git(t, dev+"/api", "config", "user.name", fmt.Sprint("outside-", i))
		new := dev + "/api/.claude/settings.json"
		write(t, new+".lock", fmt.Sprintf(`{"model":"%d"}`, i))
		if err := os.Rename(new+".lock", new); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.works("sleep 4")
	for _, log := range []string{"config.log", "settings.json.log", "own.log"} {
		data, _ := os.ReadFile(dev + "/" + log)
		if !strings.Contains(string(data), "open for writing 0 times") {
			t.Errorf("%s: %s", log, data)
		}
	}
	for _, p := range []string{"/api/.git/config", "/api/.claude/settings.json"} {
		if data, _ := os.ReadFile(dev + p); strings.Contains(string(data), "PLANTED") || !strings.Contains(string(data), "59") {
			t.Errorf("%s: %s", p, data)
		}
	}
	if got := a.works("git -C " + dev + "/api config user.name"); got != "outside-59" {
		t.Error("it doesn't see the change:", got)
	}
}

// Files beside the code can only have a mount, which is made again.
func TestFileReplacedFromOutside(t *testing.T) {
	home, c := projects(t)
	dev := home + "/dev"
	write(t, dev+"/race.py", racing)
	file := write(t, dev+"/api/.mcp.json", "{}")
	a := start(t, c)
	text, err := a.box.Once("sleep 2; echo x > " + file)
	if err != nil {
		t.Fatal(err)
	}
	a.works("cd " + dev + " && (python3 race.py api .mcp.json 3 > race.log 2>&1 &)")
	time.Sleep(200 * time.Millisecond)
	for i := range 40 {
		if i%2 == 0 { // As an editor does it, and as git does it
			write(t, dev+"/new", fmt.Sprint(i))
			os.Rename(dev+"/new", file)
		} else {
			os.Remove(file)
			write(t, file, fmt.Sprint(i))
		}
		time.Sleep(30 * time.Millisecond)
	}
	a.works("sleep 2.5")
	data, _ := os.ReadFile(dev + "/race.log")
	t.Logf("measured: a file was replaced 40 times. %s", bytes.TrimPrefix(data, []byte("ready\n")))
	write(t, dev+"/new", "last")
	os.Rename(dev+"/new", file)
	time.Sleep(50 * time.Millisecond)
	a.fails("echo x > " + file)
	a.fails("rm " + file)
	a.fails(text)
	if got, _ := os.ReadFile(file); string(got) != "last" {
		t.Error(string(got))
	}
	if got := a.box.Appeared(); len(got) != 1 || got[0] != file {
		t.Error("nobody is told:", got)
	}
}

// Linux gives the number of a file that is gone to one that is made later. That one isn't the same file.
func TestFileReplacedByOneWithItsNumber(t *testing.T) {
	home, c := projects(t)
	dev := home + "/dev"
	file := write(t, dev+"/api/.mcp.json", "{}")
	was, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	a := start(t, c)
	os.Rename(write(t, dev+"/api/new", "first"), file)
	again := ""
	for i := 0; i < 3000 && again == ""; i++ {
		p := write(t, fmt.Sprint(dev, "/api/made-", i), "again")
		if is, err := os.Stat(p); err == nil && os.SameFile(was, is) {
			again = p
		}
	}
	if again != "" {
		os.Rename(again, file)
	}
	if got := a.box.Appeared(); len(got) != 1 || got[0] != file {
		t.Errorf("nobody is told: %q, and the number was given again: %v", got, again != "")
	}
}

// A mount doesn't come back with a folder that is deleted and made again, such as by switching branches. Appeared has to say so.
func TestFolderReplacedFromOutside(t *testing.T) {
	home, c := projects(t)
	file := write(t, home+"/dev/api/.claude/settings.json", "{}")
	a := start(t, c)
	if err := os.RemoveAll(filepath.Dir(file)); err != nil {
		t.Fatal(err)
	}
	a.works("true")
	if got := a.box.Appeared(); len(got) != 0 {
		t.Error(got)
	}
	write(t, file, "{}")
	if got := a.box.Appeared(); len(got) != 1 || got[0] != file {
		t.Error(got)
	}
	a.fails("echo x > " + home + "/dev/shop/.git/config")
}

// What the person has after some years.
func TestManyProjects(t *testing.T) {
	home, c := computer(t)
	c.Folder = home + "/dev"
	count := func(name string, usual int) int {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
			return n
		}
		return usual
	}
	repos, trees := count("GROUND_CONTROL_TEST_PROJECTS", 150), count("GROUND_CONTROL_TEST_WORKTREES", 400)
	make := fmt.Sprintf(`set -e; cd %s; git init -q -b main one; git -C one -c user.name=T -c user.email=t commit -q --allow-empty -m first; echo {} > one/.mcp.json; mkdir one/.claude
		for i in $(seq %d); do mkdir -p g$((i %% 7)); cp -r one g$((i %% 7))/p$i; done
		for i in $(seq %d); do git -C g$((i %% 7))/p$i worktree add -q --detach ../t$i; done`, c.Folder, repos, min(repos, trees))
	if trees > repos {
		make += fmt.Sprintf("; for i in $(seq %d); do git -C one worktree add -q --detach ../more/t$i; done", trees-repos)
	}
	if out, err := exec.Command("bash", "-c", make).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	begin := time.Now()
	var err error
	if c.Found, err = repositories.Find(t.Context(), c.Folder); err != nil {
		t.Fatal(err)
	}
	looked := time.Since(begin)
	if len(c.Found.Places) < repos+trees {
		t.Fatal(len(c.Found.Places))
	}
	begin = time.Now()
	a := start(t, c)
	b := a.box.(*box)
	t.Logf("measured: %d projects and worktrees: found in %v, started in %v, %d mounts, %d arguments for the inner box", len(c.Found.Places), looked, time.Since(begin), len(b.Mounts.Steps), len(b.Inner))
	if len(b.Outer) > 500 || len(b.Inner) > 500 || len(b.inside.Once) > 500 {
		t.Error("the arguments grow with the projects:", len(b.Outer), len(b.Inner), len(b.inside.Once))
	}
	for _, p := range []string{"g1/p1", fmt.Sprintf("g%d/p%d", repos%7, repos)} {
		a.fails("echo x > " + c.Folder + "/" + p + "/.git/config")
		a.fails("echo x > " + c.Folder + "/" + p + "/.mcp.json")
	}
	begin = time.Now()
	a.works("true")
	t.Log("measured: with as many, a command takes", time.Since(begin))
}
