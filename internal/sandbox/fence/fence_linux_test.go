package fence

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The tests run once more in a user namespace, where they may mount. The real folder stays reachable at `real`.
const inside = "GROUND_CONTROL_TEST_FENCE"

func within(t *testing.T) bool {
	t.Helper()
	if os.Getenv(inside) != "" {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), inside+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{HostID: os.Getuid(), Size: 1}}, GidMappings: []syscall.SysProcIDMap{{HostID: os.Getgid(), Size: 1}}}
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), "NO FENCE") || err != nil && len(out) == 0 {
		if os.Getenv("GROUND_CONTROL_TEST_REQUIRE") == "1" {
			t.Fatal("this can't be tried here: ", err, string(out))
		}
		t.Skip("this can't be tried here: ", err, string(out))
	}
	if t.Log(string(out)); err != nil {
		t.Error(err)
	}
	return false
}

// show puts a fence over a folder, and gives a way to the real one.
func show(t *testing.T, dir string, keep ...string) (real string) {
	t.Helper()
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal("NO FENCE", err)
	}
	real, at := t.TempDir(), t.TempDir()
	if err := unix.Mount(dir, real, "", unix.MS_BIND, ""); err != nil {
		t.Fatal("NO FENCE", err)
	}
	s, err := Mount(at, []Folder{{dir, keep}})
	if err != nil {
		t.Fatal("NO FENCE", err)
	}
	go s.Serve()
	if err := unix.Mount(at+"/0", dir, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, p := range []string{dir, at, real} {
			unix.Unmount(p, unix.MNT_DETACH)
		}
	})
	return real
}

func sh(t *testing.T, dir, command string) (string, bool) {
	t.Helper()
	// Not cmd.Dir: Go stops one of its processors until the program has started, and this process itself answers for the folder
	cmd := exec.Command("bash", "-c", `cd "$0" && eval "$1"`, dir, command)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err == nil
}

func works(t *testing.T, dir, command string) string {
	t.Helper()
	out, ok := sh(t, dir, command)
	if !ok {
		t.Errorf("%q failed: %s", command, out)
	}
	return out
}

func fails(t *testing.T, dir, command string) {
	t.Helper()
	if out, ok := sh(t, dir, command); ok {
		t.Errorf("%q worked: %s", command, out)
	}
}

func TestFiles(t *testing.T) {
	if !within(t) {
		return
	}
	dir := t.TempDir()
	works(t, dir, "mkdir -p in/deep hooks trees/old; echo one > config; echo x > hooks/run; echo x > in/deep/name; echo x > trees/old/link; echo free > free; ln -s config link; ln -s /etc/hostname out")
	real := show(t, dir, "config", "hooks", "in/deep/name", "trees/*/link", "missing")

	for _, attack := range []string{
		"echo x > config", "echo x >> config", "echo x > CONFIG", "rm config", "mv config a", "mv free config", "ln config a", "ln free config.lock", "ln -s free config.new", "chmod 777 config", "touch config", "truncate -s 0 config",
		"echo x > link", "echo x > config.lock", "mkdir config.lock", "mkfifo config.lock", "echo x > .config.swp", "echo x > missing", "mkdir missing", "mv free missing",
		"echo x > hooks/run", "echo x > hooks/new", "rm hooks/run", "mkdir hooks/a", "mv hooks a", "rm -r hooks", "chmod 777 hooks", "mv hooks/run a", "ln hooks/run a", "mv free hooks/a",
		"mv in a", "mv in/deep a", "rm -r in", "echo x > in/deep/name", "mv trees a", "mv trees/old a", "echo x > trees/old/link", "mkdir a && mv a trees/new", "ln -s in trees/new", "ln -s in in/deep/name2 && false",
		"python3 -c 'import os; os.open(\"config\", os.O_RDWR)'", "python3 -c 'import os; f = os.open(\"config\", os.O_RDONLY); os.open(f\"/proc/self/fd/{f}\", os.O_RDWR)'",
		"python3 -c 'import os; f = os.open(\"config\", os.O_PATH); os.open(f\"/proc/self/fd/{f}\", os.O_RDWR)'",
		"python3 -c 'import os; f = os.open(\"config\", os.O_RDONLY); os.fchmod(f, 0o777)'",
		"python3 -c 'import ctypes, os; c = ctypes.CDLL(None); os._exit(0 if c.renameat2(-100, b\"free\", -100, b\"config\", 2) == 0 else 1)'",
	} {
		fails(t, dir, attack)
	}
	if got := works(t, real, "cat config hooks/run in/deep/name trees/old/link; ls -A | tr '\\n' ' '"); got != "one\nx\nx\nx\na config free hooks in link out trees" {
		t.Errorf("%q", got)
	}
	works(t, dir, "rmdir a; echo two > free && cat free && mv free b && echo 3 >> b && ln b c && chmod 600 c && touch -d @5 c && rm b && truncate -s 3 c")
	if got := works(t, real, "cat c; stat -c '%a %h' c"); got != "two600 1" {
		t.Errorf("%q", got)
	}
	// Its own
	works(t, dir, "mkdir trees/mine && echo x > trees/mine/link && mv trees/mine/link trees/mine/other && rm -r trees/mine")
	// The name of a folder that is gone isn't its own any more
	works(t, dir, "mkdir trees/later trees/again && rmdir trees/later && mv trees/again again && rmdir again")
	works(t, real, "mkdir trees/later trees/again && echo y > trees/later/link")
	for _, attack := range []string{"echo x > trees/later/link", "echo x > trees/again/link", "mv trees/later a", "rmdir trees/again"} {
		fails(t, dir, attack)
	}
	works(t, dir, "mkdir trees/mine")
	works(t, real, "rmdir trees/mine && mkdir other trees/mine && rmdir other")
	works(t, dir, `python3 -c '
import os
f = open("one", "w"); os.rename("one", "two"); os.fchmod(f.fileno(), 0o640); os.utime(f.fileno(), (5, 5)); assert os.stat("two").st_mode & 0o777 == 0o640
os.remove("two"); os.fchmod(f.fileno(), 0o600); assert os.fstat(f.fileno()).st_mode & 0o777 == 0o600
'`)
	works(t, real, "rm -r trees/later trees/again trees/mine")
	// A link leads where it leads in the sandbox
	if a, b := works(t, dir, "cat out"), works(t, "/", "cat /etc/hostname"); a != b {
		t.Error(a, b)
	}
	// Changes from outside are there at once, also for what is open already
	works(t, real, "echo longer than before > c; mkdir n; echo x > n/a; echo new > config.lock && mv config.lock config")
	if got := works(t, dir, "cat c n/a config"); got != "longer than before\nx\nnew" {
		t.Errorf("%q", got)
	}
	fails(t, dir, "echo x >> config")
	fails(t, dir, "echo x >> config.lock")
	works(t, dir, `python3 -c '
import mmap, os, socket
f = open("open", "wb+"); f.write(b"a" * 100000); f.flush(); os.rename("open", "moved"); assert os.fstat(f.fileno()).st_size == 100000
os.remove("moved"); assert os.fstat(f.fileno()).st_nlink == 0; f.seek(99999); assert f.read() == b"a"
with open("mapped", "wb+") as f:
    f.write(b"b" * 300000); f.flush()
    m = mmap.mmap(f.fileno(), 0); m[200000:200003] = b"xyz"; m.flush()
assert open("mapped", "rb").read()[199999:200004] == b"bxyzb"
f = os.open("log", os.O_CREAT | os.O_WRONLY | os.O_APPEND); g = os.open("log", os.O_WRONLY | os.O_APPEND); os.write(f, b"1"); os.write(g, b"2"); os.write(f, b"3")
assert open("log").read() == "123"
s = socket.socket(socket.AF_UNIX); s.bind("socket"); s.listen(); c = socket.socket(socket.AF_UNIX); c.connect("socket")
for i in range(3000): open("n/%d" % i, "w").close()
assert len(os.listdir("n")) == 3001
'`)
	if got := works(t, real, "ls n | wc -l; cat log; ls -A n | head -c 3"); got != "3001\n1230\n1" {
		t.Errorf("%q", got)
	}
}

func TestGit(t *testing.T) {
	if !within(t) {
		return
	}
	dir := t.TempDir()
	works(t, dir, "git init -q -b main && git commit -q --allow-empty -m first")
	real := show(t, dir+"/.git", "config", "hooks", "commondir", "worktrees/*/gitdir", "worktrees/*/commondir")
	works(t, dir, `set -e
		for i in $(seq 30); do echo $i > f$i; git add f$i; git commit -qm $i; git branch b$i; done
		git -c gc.auto=0 stash list; echo y >> f1; git stash -q; git stash pop -q; git commit -qam y
		git switch -qc side HEAD~5; echo z > z; git add z; git commit -qm z; git rebase -q main; git merge -q --no-edit main; git tag -a t -m t
		git worktree add -q --detach tree; git -C tree commit -q --allow-empty -m tree; git worktree remove tree
		git gc -q --prune=now; git fsck --strict; git status --porcelain; git log --oneline | wc -l; git clone -q . copy; rm -r copy`)
	fails(t, dir, "git config user.name x")
	// Both sides at the same time, with git changing its settings outside
	var all sync.WaitGroup
	end := time.Now().Add(3 * time.Second)
	all.Add(2)
	go func() {
		defer all.Done()
		for i := 0; time.Now().Before(end); i++ {
			works(t, dir, fmt.Sprintf("GIT_DIR=%s GIT_WORK_TREE=%s git config user.name n%d", real, dir, i))
		}
	}()
	go func() {
		defer all.Done()
		for time.Now().Before(end) {
			works(t, dir, "git status --porcelain && git log -1 --oneline && git config user.name || true")
			fails(t, dir, "echo x >> .git/config")
		}
	}()
	works(t, dir, "for i in $(seq 40); do echo $i > g; git add g; git commit -qm $i; done; git fsck")
	all.Wait()
	if data, _ := os.ReadFile(filepath.Join(real, "config")); strings.Contains(string(data), "x\n") {
		t.Error("something was planted: ", string(data))
	}
}
