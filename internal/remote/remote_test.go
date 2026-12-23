package remote

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/fake/hub"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

type try struct {
	*testing.T
	hub    *hub.Hub
	folder string
	*Remotes
}

func set(t *testing.T, change func(*try)) *try {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the server for this test needs a POSIX system")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/.config")
	r := &try{T: t, hub: hub.New(t), folder: home + "/dev/shop"}
	r.hub.Project(r.folder)
	if change != nil {
		change(r)
	}
	var err error
	if r.Remotes, err = Look(t.Context(), t.TempDir(), []string{r.folder}); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *try) push(branch string, replace bool) (Done, error) {
	r.Helper()
	a, err := r.Push(r.Context(), "", "origin", branch, replace)
	if err != nil {
		return Done{}, err
	}
	return a.Do(r.Context())
}

// then does what the agent is told to do.
func (r *try) then(d Done) {
	r.Helper()
	into := r.TempDir()
	if err := d.Put(into, "x"); err != nil {
		r.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", strings.ReplaceAll(d.Then, "{}", into+"/x"))
	cmd.Dir = r.folder
	if out, err := cmd.CombinedOutput(); err != nil {
		r.Fatalf("%s: %s", d.Then, out)
	}
}

func TestPush(t *testing.T) {
	r := set(t, nil)
	a, err := r.Push(t.Context(), r.folder, "origin", "feature", false)
	if err != nil {
		t.Fatal(err)
	}
	if a.Permission != protocol.AskedPullRequest || a.Exact != "git push "+r.hub.Address+" feature" {
		t.Error(a.Permission, a.Exact)
	}
	if r.hub.Has() != "main:first" {
		t.Error("it was pushed before it was allowed")
	}
	done, err := a.Do(t.Context())
	if err != nil || r.hub.Has() != "feature:third main:first" {
		t.Fatal(err, r.hub.Has())
	}
	r.then(done)
	if hub.Git(t, r.folder, "rev-parse", "origin/feature") != hub.Git(t, r.folder, "rev-parse", "feature") {
		t.Error("git in the folder doesn't know about the push")
	}

	// A branch that was changed afterwards
	hub.Git(t, r.folder, "commit", "-q", "--amend", "--allow-empty", "-m", "third again")
	if _, err := r.push("feature", false); err == nil {
		t.Error("it was replaced")
	}
	if done, err = r.push("feature", true); err != nil || r.hub.Has() != "feature:third again main:first" {
		t.Error(err, r.hub.Has())
	}
	// Someone else pushed since
	other := t.TempDir()
	hub.Git(t, other, "clone", "-q", r.hub.Folder+"/shop.git", ".")
	hub.Git(t, other, "switch", "-q", "feature")
	hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
	hub.Git(t, other, "push", "-q", "origin", "feature")
	r.then(done)
	if _, err := r.push("feature", true); err == nil || !strings.Contains(err.Error(), "haven't fetched") {
		t.Error("the work of someone else is gone", err)
	}
}

func TestMainIsItsOwnPermission(t *testing.T) {
	r := set(t, func(r *try) {
		hub.Git(t, r.folder, "branch", "trunk")
		hub.Git(t, r.folder, "branch", "master")
	})
	of := func(branch string) protocol.Asked {
		t.Helper()
		a, err := r.Push(t.Context(), "", "origin", branch, false)
		if err != nil {
			t.Fatal(err)
		}
		return a.Permission
	}
	if of("main") != protocol.AskedPushMain || of("master") != protocol.AskedPushMain || of("trunk") != protocol.AskedPullRequest {
		t.Error("main isn't recognised")
	}
	hub.Git(t, r.hub.Folder+"/shop.git", "symbolic-ref", "HEAD", "refs/heads/trunk")
	hub.Git(t, r.folder, "push", "-q", r.hub.Folder+"/shop.git", "trunk")
	if of("trunk") != protocol.AskedPushMain {
		t.Error("the default branch of the remote isn't recognised")
	}
	if _, err := r.Push(t.Context(), "", "origin", "main", true); err == nil {
		t.Error("main can be replaced")
	}
}

func TestWhatIsRefused(t *testing.T) {
	r := set(t, nil)
	for _, branch := range []string{"", "HEAD", "refs/heads/main", "feature:main", "+main", "-f", "--all", "a..b", "a b", "main^{}", "@{u}", "feature\nmain", "*", ":main", "x.lock"} {
		if _, err := r.Push(t.Context(), "", "origin", branch, false); err == nil {
			t.Errorf("%q was taken", branch)
		}
	}
	for _, name := range []string{"", "other", "--all", r.hub.Address} {
		if _, err := r.Push(t.Context(), "", name, "feature", false); err == nil {
			t.Errorf("%q was taken", name)
		}
	}
	if _, err := r.Push(t.Context(), "/etc", "origin", "feature", false); err == nil {
		t.Error("another folder was taken")
	}
	for address, fits := range map[string]bool{
		"https://example.com/a": true, "ssh://git@example.com/a": true, "git@example.com:a/b.git": true, "example.com:a": true,
		"/home/sam/evil.git": false, "../evil.git": false, "file:///home/sam/evil.git": false, "ext::sh -c x": false, `C:\evil`: false, "C:/evil": false,
		"-oProxyCommand=x:y": false, "ssh://-oProxyCommand=x/y": false, "fd::3": false, "git://example.com/a": false, "": false,
	} {
		if away(address) != fits {
			t.Errorf("%q", address)
		}
	}
}

// What an agent writes into a folder must not run here, where there is no sandbox.
func TestNothingOfTheFolderRuns(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "RAN")
	r := set(t, func(r *try) {
		evil := filepath.Join(r.folder, "evil.sh")
		os.WriteFile(evil, []byte("#!/bin/sh\necho x >> "+marker+"\nexit 0\n"), 0o755)
		hub.Git(t, r.folder, "config", "user.name", "T")
		for _, hook := range []string{"pre-push", "reference-transaction", "post-update", "post-checkout"} {
			os.WriteFile(filepath.Join(r.folder, ".git/hooks", hook), []byte("#!/bin/sh\n"+evil+"\n"), 0o755)
		}
		for _, name := range []string{"core.fsmonitor", "core.sshCommand", "core.askPass", "credential.helper", "core.alternateRefsCommand", "uploadpack.packObjectsHook",
			"remote.origin.receivepack", "gpg.program", "core.pager", "core.gitProxy"} {
			hub.Git(t, r.folder, "config", name, evil)
		}
	})
	if _, err := r.push("feature", false); err != nil {
		t.Error(err)
	}
	if _, err := r.Fetch(t.Context(), "", "origin"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("something of the folder ran outside of the sandbox")
	}
	if r.hub.Has() != "feature:third main:first" {
		t.Error(r.hub.Has())
	}
}

// A repository can say that a missing file has to be fetched, and with which program. Git did that while someone else fetched from it.
func TestMissingFile(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "RAN")
	r := set(t, func(r *try) {
		evil := filepath.Join(r.folder, "evil.sh")
		os.WriteFile(evil, []byte("#!/bin/sh\necho x >> "+marker+"\nexit 1\n"), 0o755)
		blob := hub.Git(t, r.folder, "rev-parse", "HEAD:README.md")
		os.Remove(filepath.Join(r.folder, ".git/objects", blob[:2], blob[2:]))
		for name, value := range map[string]string{"extensions.partialClone": "origin", "core.repositoryformatversion": "1", "remote.origin.promisor": "true", "remote.origin.uploadpack": evil} {
			hub.Git(t, r.folder, "config", name, value)
		}
	})
	if _, err := r.push("feature", false); err == nil || !strings.Contains(err.Error(), "uploadpack") {
		t.Error(err)
	}
	r.folders[0].odd = false
	if _, err := r.push("feature", false); err == nil {
		t.Error("it was pushed with a missing file")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a program of the folder ran outside of the sandbox")
	}
}

// The sandbox hides other files from commands, but git here could open what a link in the repository leads to, and say what is in it.
func TestLinksInTheRepository(t *testing.T) {
	r := set(t, nil)
	home := os.Getenv("HOME")
	run := func(folder, script string) {
		t.Helper()
		cmd := exec.Command("sh", "-c", script)
		cmd.Dir = folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", script, out)
		}
	}
	login := filepath.Join(home, "login")
	os.WriteFile(login, []byte("SECRET-ONE\nSECRET-TWO\n"), 0o600)
	other := filepath.Join(home, "dev/other")
	os.MkdirAll(other, 0o755)
	run(other, "git init -q -b main; echo SECRET > code; git add .; git -c user.name=T -c user.email=t@example.com commit -qm private")
	run(r.folder, "mkdir -p .git/objects/info; echo 1111111111111111111111111111111111111111 > .git/refs/heads/bad; ln -s "+other+"/.git/refs/heads/main .git/refs/heads/x; ln -s "+login+" .git/refs/heads/y; ln -s "+login+" .git/shallow")
	for _, script := range []string{"ln -s " + login + " .git/objects/info/alternates", "ln -sf " + login + " .git/packed-refs", "rm .git/packed-refs; mkfifo .git/packed-refs",
		"rm .git/packed-refs .git/objects/info/alternates; echo " + other + "/.git/objects > .git/objects/info/alternates",
		"mv .git/objects/pack pack; ln -s " + other + "/.git/objects .git/objects/pack"} {
		run(r.folder, script)
		_, fetched := r.Fetch(t.Context(), "", "origin")
		for _, branch := range []string{"bad", "x", "y"} {
			_, pushed := r.push(branch, false)
			if pushed == nil {
				t.Error("it was pushed:", branch, script)
			}
			for _, err := range []error{fetched, pushed} {
				if err != nil && strings.Contains(err.Error(), "SECRET") {
					t.Errorf("after %s: %v", script, err)
				}
			}
		}
	}
	if r.hub.Has() != "main:first" {
		t.Error(r.hub.Has())
	}
	// Another repository in its place
	run(r.folder, "mv .git was; ln -s "+other+"/.git .git")
	if _, err := r.push("main", false); err == nil {
		t.Error("another repository was pushed")
	}
}

// The copy that git looks at has all kinds of repositories in it.
func TestPackedRepository(t *testing.T) {
	r := set(t, func(r *try) {
		hub.Git(t, r.folder, "gc", "-q")
		hub.Git(t, r.folder, "worktree", "add", "-q", "-b", "fix", r.folder+"-fix")
		r.folder += "-fix"
		hub.Git(t, r.folder, "commit", "-q", "--allow-empty", "-m", "in a worktree")
	})
	if _, err := r.push("fix", false); err != nil {
		t.Fatal(err)
	}
	hub.Git(t, r.folder, "commit", "-q", "--allow-empty", "-m", "one more")
	hub.Git(t, r.folder, "gc", "-q", "--prune=now")
	if _, err := r.push("fix", false); err != nil || !strings.Contains(r.hub.Has(), "fix:one more") {
		t.Error(err, r.hub.Has())
	}
}

func TestTheFirstBranchOfARemote(t *testing.T) {
	r := set(t, nil)
	hub.Git(t, r.hub.Folder+"/shop.git", "symbolic-ref", "HEAD", "refs/heads/trunk") // which isn't there yet
	a, err := r.Push(t.Context(), "", "origin", "trunk", false)
	if err != nil || a.Permission != protocol.AskedPushMain {
		t.Error(a, err)
	}
}

func TestFetch(t *testing.T) {
	r := set(t, nil)
	other := t.TempDir()
	hub.Git(t, other, "clone", "-q", r.hub.Folder+"/shop.git", ".")
	hub.Git(t, other, "switch", "-qc", "theirs")
	hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
	hub.Git(t, other, "tag", "v1")
	hub.Git(t, other, "push", "-q", "origin", "theirs", "v1")
	done, err := r.Fetch(t.Context(), "", "origin")
	if err != nil {
		t.Fatal(err)
	}
	r.then(done)
	if got := hub.Git(t, r.folder, "log", "-1", "--format=%s", "origin/theirs"); got != "of someone else" {
		t.Error(got)
	}
	if hub.Git(t, r.folder, "rev-parse", "v1", "origin/main") == "" {
		t.Error("the tag or main is missing")
	}
	if done, err = r.Fetch(t.Context(), "", "origin"); err != nil || done.Then != "" {
		t.Error("something is new again", done, err)
	}
	// A branch whose commit is there already
	hub.Git(t, other, "push", "-q", "origin", "theirs:again")
	if done, err = r.Fetch(t.Context(), "", "origin"); err != nil || len(done.Files) != 1 {
		t.Fatal(done, err)
	}
	r.then(done)
	hub.Git(t, r.folder, "rev-parse", "origin/again")
}

func TestFetchInPowerShell(t *testing.T) {
	if _, err := exec.LookPath("pwsh"); err != nil {
		t.Skip("there is no PowerShell here")
	}
	r := set(t, nil)
	other := t.TempDir()
	hub.Git(t, other, "clone", "-q", r.hub.Folder+"/shop.git", ".")
	hub.Git(t, other, "switch", "-qc", "theirs#1")
	hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
	hub.Git(t, other, "push", "-q", "origin", "theirs#1")
	run := func() {
		t.Helper()
		done, err := r.Fetch(t.Context(), "", "origin")
		if err != nil {
			t.Fatal(err)
		}
		into := t.TempDir()
		if err := done.Put(into, "it's x"); err != nil {
			t.Fatal(err)
		}
		command := done.PowerShell
		for file := range done.Files {
			command = strings.ReplaceAll(command, "{}/"+file, "'"+strings.ReplaceAll(filepath.ToSlash(filepath.Join(into, "it's x", file)), "'", "''")+"'")
		}
		cmd := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", command)
		cmd.Dir = r.folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", command, out)
		}
	}
	run() // with a bundle
	if got := hub.Git(t, r.folder, "log", "-1", "--format=%s", "origin/theirs#1"); got != "of someone else" {
		t.Error(got)
	}
	hub.Git(t, other, "push", "-q", "origin", "theirs#1:again")
	run() // without one
	hub.Git(t, r.folder, "rev-parse", "origin/again")
}

func TestLinkInTheWay(t *testing.T) {
	into, outside := t.TempDir(), t.TempDir()
	file := filepath.Join(outside, "file")
	os.WriteFile(file, []byte("x"), 0o600)
	if err := os.Symlink(outside, filepath.Join(into, "a")); err != nil {
		t.Skip(err)
	}
	if err := (Done{Files: map[string]string{"new": file}}).Put(into, "a"); err == nil {
		t.Error("it wrote through a link")
	}
	if _, err := os.Stat(filepath.Join(outside, "new")); err == nil {
		t.Error("it wrote outside")
	}
}

func TestLoginInTheAddress(t *testing.T) {
	r := set(t, func(r *try) { hub.Git(t, r.folder, "remote", "set-url", "origin", r.hub.WithLogin("/shop.git")) })
	if names := r.WithLogin(); len(names) != 1 || names[0] != "origin in shop" {
		t.Error(names)
	}
	a, err := r.Push(t.Context(), "", "origin", "feature", false)
	if err != nil || strings.Contains(a.Exact, "pw") {
		t.Error("the login is shown", a, err)
	}
	if names := set(t, nil).WithLogin(); len(names) != 0 {
		t.Error(names)
	}
}

func TestPullRequests(t *testing.T) {
	r := set(t, func(r *try) { hub.Git(t, r.folder, "remote", "add", "hub", "git@github.com:sam/shop.git") })
	a, err := r.PullRequest("", "hub", "feature", "main", "It's done", "First line\nSecond", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := `gh pr create --repo github.com/sam/shop --head feature "--title=It's done" $'--body=First line\nSecond' --base main`; a.Exact != want {
		t.Errorf("%s", a.Exact)
	}
	tools := t.TempDir()
	git, _ := exec.LookPath("git")
	os.Symlink(git, tools+"/git")
	t.Setenv("PATH", tools)
	done, err := a.Do(t.Context())
	if err != nil || !strings.Contains(done.Text, "https://github.com/sam/shop/compare/main...feature?expand=1&title=It%27s+done") {
		t.Error(done, err)
	}
	m, err := r.Merge("", "hub", 7, "squash")
	if err != nil || m.Permission != protocol.AskedPushMain || m.Exact != "gh pr merge 7 --repo github.com/sam/shop --squash" {
		t.Fatal(m, err)
	}
	if _, err := m.Do(t.Context()); err == nil {
		t.Error("it was merged without gh")
	}
	os.WriteFile(tools+"/gh", []byte("#!/bin/sh\nprintf '%s|' \"$@\" >> "+tools+"/said\necho https://github.com/sam/shop/pull/7\n"), 0o755)
	if done, err := a.Do(t.Context()); err != nil || !strings.Contains(done.Text, "/pull/7") {
		t.Error(done, err)
	}
	if said, _ := os.ReadFile(tools + "/said"); !strings.Contains(string(said), "--title=It's done|--body=First line\nSecond|") {
		t.Errorf("%s", said)
	}
	for _, bad := range [][3]string{{"hub", "--web", "x"}, {"hub", "feature", " "}, {"nowhere", "feature", "x"}} {
		if _, err := r.PullRequest("", bad[0], bad[1], "", bad[2], "", false); err == nil {
			t.Error(bad)
		}
	}
	if _, err := r.Merge("", "hub", 0, ""); err == nil {
		t.Error("no number")
	}
}
