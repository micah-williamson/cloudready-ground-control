package remote

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// elsewhere has the repository "shop" outside of the folder of the agent, which has another one.
func elsewhere(t *testing.T, change func(*try)) (r *try, home string) {
	t.Helper()
	r = set(t, func(r *try) {
		home = os.Getenv("HOME")
		if err := os.Rename(r.folder, home+"/shop"); err != nil {
			t.Fatal(err)
		}
		r.folder = home + "/shop"
		os.MkdirAll(home+"/dev/own", 0o755)
		hub.Git(t, home+"/dev/own", "init", "-q")
		if change != nil {
			change(r)
		}
	})
	os.MkdirAll(home+"/settings", 0o700)
	return r, home
}

func (r *try) shell(folder, script string) {
	r.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = folder
	if out, err := cmd.CombinedOutput(); err != nil {
		r.Fatalf("%s: %s", script, out)
	}
}

func TestARepositoryOutsideOfTheFolder(t *testing.T) {
	r, home := elsewhere(t, nil)
	os.MkdirAll(r.folder+"/src/deep", 0o755)
	for _, folder := range []string{r.folder, r.folder + "/src/deep"} {
		if _, err := r.pushFrom(folder, "feature"); err == nil || !strings.Contains(err.Error(), "outside of your folder") {
			t.Error(folder, err)
		}
	}
	r.Everywhere(home + "/settings")
	a, err := r.Push(t.Context(), r.folder+"/src/deep", "origin", "main", false)
	if err != nil || a.Permission != protocol.AskedPushMain || a.Folder != r.folder || a.Exact != "git push "+r.hub.Address+" main" {
		t.Fatal(a, err)
	}
	if r.hub.Has() != "main:first" {
		t.Error("it was pushed before it was allowed")
	}
	done, err := r.pushFrom(r.folder+"/src/deep", "feature")
	if err != nil || r.hub.Has() != "feature:third main:first" || done.Folder != r.folder+"/src/deep" {
		t.Fatal(done, err, r.hub.Has())
	}
	r.then(done)
	if _, err := r.Fetch(t.Context(), r.folder, "origin"); err != nil {
		t.Error(err)
	}
	// A worktree is the same repository, and the question names that one
	hub.Git(t, r.folder, "worktree", "add", "-q", "-b", "fix", home+"/fix")
	if a, err := r.Push(t.Context(), home+"/fix", "origin", "fix", false); err != nil || a.Folder != r.folder {
		t.Error(a, err)
	}
	if n := len(r.repositories); n != 2 {
		t.Error(n, "repositories are known")
	}
	hub.Git(t, r.folder, "remote", "add", "hub", "git@github.com:sam/shop.git")
	if a, err := r.PullRequest(t.Context(), r.folder, "hub", "feature", "", "x", "", false); err != nil || a.Folder != r.folder {
		t.Error(a, err)
	}
	if a, err := r.Merge(t.Context(), r.folder, "hub", 7, ""); err != nil || a.Permission != protocol.AskedPushMain || a.Folder != r.folder {
		t.Error(a, err)
	}
	// Without a folder it is still the one of the folder
	if _, err := r.Push(t.Context(), "", "origin", "main", false); err == nil || !strings.Contains(err.Error(), home+"/dev/own") {
		t.Error(err)
	}
	for folder, why := range map[string]string{home: "isn't in a repository", "/": "isn't in a repository", home + "/none": "isn't there", "shop": "full path"} {
		if _, err := r.pushFrom(folder, "main"); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v, and not %q", folder, err, why)
		}
	}
}

// Only the worktree is in the folder, and its repository outside.
func TestAWorktreeOfOneOutsideOfTheFolder(t *testing.T) {
	r, home := elsewhere(t, func(r *try) { hub.Git(t, r.folder, "worktree", "add", "-q", os.Getenv("HOME")+"/dev/tree", "main") })
	r.found = r.found.Only()
	r.look(home + "/dev")
	r.Everywhere(home + "/settings")
	if _, err := r.pushFrom(home+"/dev/tree", "feature"); err != nil || r.hub.Has() != "feature:third main:first" {
		t.Error(err, r.hub.Has())
	}
}

func TestARepositoryThatIsMadeLaterWithoutTheSandbox(t *testing.T) {
	r, home := elsewhere(t, nil)
	r.Everywhere(home + "/settings")
	for _, at := range []string{home + "/clone", home + "/dev/clone"} {
		hub.Git(t, home, "clone", "-q", r.hub.Folder+"/shop.git", at)
		hub.Git(t, at, "switch", "-qc", filepath.Base(filepath.Dir(at)))
		// Its address is a path on this computer, where a push would run hooks
		if _, err := r.pushFrom(at, "main"); err == nil || !strings.Contains(err.Error(), "https, http or ssh") {
			t.Error(err)
		}
		// What it says at this moment counts, also for a remote that was used before
		branch := filepath.Base(filepath.Dir(at))
		hub.Git(t, at, "remote", "add", "hub", r.hub.Address)
		if a, err := r.Push(t.Context(), at, "hub", branch, false); err != nil || a.Folder != at || a.Exact != "git push "+r.hub.Address+" "+branch {
			t.Error(a, err)
		}
		hub.Git(t, at, "remote", "set-url", "hub", "git@github.com:sam/other.git")
		if a, err := r.Merge(t.Context(), at, "hub", 7, ""); err != nil || !strings.Contains(a.Exact, "sam/other") {
			t.Error(a, err)
		}
		hub.Git(t, at, "remote", "set-url", "hub", r.hub.Folder+"/shop.git")
		if _, err := r.Push(t.Context(), at, "hub", branch, false); err == nil || !strings.Contains(err.Error(), "https, http or ssh") {
			t.Error(err)
		}
		hub.Git(t, at, "remote", "set-url", "hub", r.hub.Address)
		hub.Git(t, at, "config", "remote.late.uploadpack", "x")
		if _, err := r.Push(t.Context(), at, "hub", branch, false); err == nil || !strings.Contains(err.Error(), "uploadpack") {
			t.Error(err)
		}
		hub.Git(t, at, "config", "--unset", "remote.late.uploadpack")
		if _, err := r.Push(t.Context(), at, "none", "main", false); err == nil || !strings.Contains(err.Error(), "has no remote with this name") {
			t.Error(err)
		}
	}
	// Another one in the place of the one that was allowed
	hub.Git(t, home, "clone", "-q", home+"/clone", "clone-2")
	branch := filepath.Base(home)
	a, err := r.Push(t.Context(), home+"/clone", "hub", branch, false)
	if err != nil {
		t.Fatal(err)
	}
	r.shell(home, "mv clone was && mv clone-2 clone")
	if _, err := a.Do(t.Context()); !errors.Is(err, errOther) || r.hub.Has() != "main:first" {
		t.Error("what was allowed for one repository was done with another", err, r.hub.Has())
	}
}

// A file system gives the number of a folder that was deleted to the next one that is made. So a clone could be taken for the one before it, and its code
// would go to the address of that one.
func TestACloneInThePlaceOfAnother(t *testing.T) {
	r, home := elsewhere(t, nil)
	r.Everywhere(home + "/settings")
	r.shell(home, "git init -q -b main private && cd private && git -c user.name=T -c user.email=t@example.com commit -q --allow-empty -m private && git branch work")
	for i, second := range []string{"one", "two", "one", "two"} {
		first := fmt.Sprintf("first%d", i)
		r.shell(home, "git clone -q shop one && cd one && git branch "+first+" && git remote set-url origin "+r.hub.Address+" && git remote add hub git@github.com:sam/shop.git")
		if _, err := r.pushFrom(home+"/one", first); err != nil {
			t.Fatal(err)
		}
		has := r.hub.Has()
		r.shell(home, "rm -rf one && git clone -q private "+second+" && cd "+second+
			" && git branch work origin/work && git remote set-url origin http://127.0.0.1:1/private.git && git remote add hub git@github.com:sam/private.git")
		at := home + "/" + second
		if _, err := r.pushFrom(at, "work"); err == nil || !strings.Contains(err.Error(), "127.0.0.1:1") || r.hub.Has() != has {
			t.Error("it went to the address of the one before", err, r.hub.Has())
		}
		if a, err := r.Merge(t.Context(), at, "hub", 7, ""); err != nil || !strings.Contains(a.Exact, "sam/private") || a.Folder != at {
			t.Error(a, err)
		}
		if a, err := r.PullRequest(t.Context(), at, "hub", "work", "", "x", "", false); err != nil || !strings.Contains(a.Exact, "sam/private") || a.Folder != at {
			t.Error(a, err)
		}
		r.shell(home, "rm -rf "+second)
	}
}

func TestARepositoryThatMoved(t *testing.T) {
	r, home := elsewhere(t, nil)
	r.Everywhere(home + "/settings")
	if _, err := r.Push(t.Context(), r.folder, "origin", "feature", false); err != nil {
		t.Fatal(err)
	}
	r.shell(home, "mv shop moved")
	if done, err := r.pushFrom(home+"/moved", "feature"); err != nil || done.Folder != home+"/moved" || r.hub.Has() != "feature:third main:first" {
		t.Error(done, err, r.hub.Has())
	}
}

// Those of another user of the computer, and the settings of Outpost.
func TestRepositoriesThatStayClosed(t *testing.T) {
	r, home := elsewhere(t, nil)
	r.Everywhere(home + "/settings")
	defer func(was func(string) bool) { mine = was }(mine)
	for _, foreign := range []string{"/shop/.git", "/shop/.git/config"} {
		mine = func(path string) bool { return path != home+foreign }
		if _, err := r.pushFrom(r.folder, "feature"); err == nil || !strings.Contains(err.Error(), "another user") {
			t.Error(foreign, err)
		}
	}
	mine = func(string) bool { return true }
	with := "git init -q . && git remote add origin " + r.hub.Address + " && git -c user.name=T -c user.email=t@example.com commit -q --allow-empty -m x"
	os.MkdirAll(home+"/settings/in", 0o755)
	os.MkdirAll(home+"/around", 0o755)
	r.shell(home+"/settings/in", with+" && git worktree add -q ../../tree -b tree")  // only its Git folder is in there
	r.shell(home+"/around", with+" && git worktree add -q ../settings/tree -b tree") // only its files are
	r.shell(home, "ln -s settings/in link")
	for _, at := range []string{"/settings/in", "/tree", "/settings/tree", "/link"} {
		if _, err := r.pushFrom(home+at, "tree"); err == nil || !strings.Contains(err.Error(), "closed for agents") {
			t.Error(at, err)
		}
	}
	if r.hub.Has() != "main:first" {
		t.Error(r.hub.Has())
	}
}

func TestAPartOfARepository(t *testing.T) {
	r, home := elsewhere(t, nil)
	r.Everywhere(home + "/settings")
	r.shell(home, "git clone -q --shared shop part && cd part && git branch part && git remote set-url origin "+r.hub.Address)
	if _, err := r.pushFrom(home+"/part", "part"); err == nil || !strings.Contains(err.Error(), "git clone --shared") {
		t.Error(err)
	}
	// What it says to do works
	r.shell(home+"/part", "git repack -q -a -d && rm .git/objects/info/alternates")
	if _, err := r.pushFrom(home+"/part", "part"); err != nil {
		t.Error(err)
	}
}

func TestManyAtOnceWithoutTheSandbox(t *testing.T) {
	r, home := elsewhere(t, nil)
	r.Everywhere(home + "/settings")
	for i := range 4 {
		r.shell(home, fmt.Sprintf("git clone -q shop c%d && cd c%d && git remote set-url origin %s && git branch b%d", i, i, r.hub.Address, i))
	}
	var all sync.WaitGroup
	for i := range 12 {
		all.Go(func() {
			at := fmt.Sprintf("%s/c%d", home, i%4)
			if _, err := r.Fetch(t.Context(), at, "origin"); err != nil {
				t.Error(err)
			}
			if i < 4 {
				if _, err := r.pushFrom(at, fmt.Sprintf("b%d", i)); err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	if len(r.repositories) != 5 {
		t.Error(len(r.repositories), "repositories are known")
	}
}

// A repository that was prepared for this is the same trap outside of the folder.
func TestAPreparedRepositoryOutsideOfTheFolder(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "RAN")
	r, home := elsewhere(t, func(r *try) {
		evil := filepath.Join(r.folder, "evil.sh")
		os.WriteFile(evil, []byte("#!/bin/sh\necho x >> "+marker+"\nexit 0\n"), 0o755)
		for _, hook := range []string{"pre-push", "reference-transaction", "post-update"} {
			os.WriteFile(filepath.Join(r.folder, ".git/hooks", hook), []byte("#!/bin/sh\n"+evil+"\n"), 0o755)
		}
		for _, name := range []string{"core.fsmonitor", "core.sshCommand", "core.askPass", "credential.helper", "uploadpack.packObjectsHook", "remote.origin.receivepack", "core.gitProxy"} {
			hub.Git(t, r.folder, "config", name, evil)
		}
	})
	r.Everywhere(home + "/settings")
	os.WriteFile(home+"/login", []byte("SECRET\n"), 0o600)
	r.shell(r.folder, "ln -s "+home+"/login .git/refs/heads/link; mkdir -p .git/objects/info; ln -s "+home+"/login .git/objects/info/alternates")
	if _, err := r.pushFrom(r.folder, "feature"); err != nil || r.hub.Has() != "feature:third main:first" {
		t.Error(err, r.hub.Has())
	}
	if _, err := r.pushFrom(r.folder, "link"); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Error(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("something of the repository ran")
	}
	git := func(name, script string) string {
		at := home + "/" + name
		os.MkdirAll(at, 0o755)
		r.shell(at, script)
		return at
	}
	with := "git init -q; git remote add origin " + r.hub.Address + "; "
	for folder, why := range map[string]string{
		git("settings", with): "closed for agents",
		git("program", with+"git config remote.origin.uploadpack x"):                "uploadpack",
		git("path", "git init -q; git remote add origin "+r.hub.Folder+"/shop.git"): "https, http or ssh",
		git("ext", "git init -q; git remote add origin 'ext::sh -c x'"):             "https, http or ssh",
		git("link", "ln -s ../shop/.git .git"):                                      "is a link",
		git("said", "echo 'gitdir: "+home+"/shop/.git' > .git"):                     "knows this folder",
		git("config", with+"mv .git/config x; ln -s ../x .git/config"):              "elsewhere",
		git("pipe", with+"rm .git/config; mkfifo .git/config"):                      "no settings that git wrote",
	} {
		if _, err := r.pushFrom(folder, "main"); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v, and not %q", folder, err, why)
		}
	}
	// One that couldn't be used counts once it is repaired, also in the folder
	own := home + "/dev/own"
	r.shell(own, "git remote add origin "+r.hub.Address+" && git config remote.origin.uploadpack x")
	if _, err := r.pushFrom(own, "main"); err == nil || !strings.Contains(err.Error(), "uploadpack") {
		t.Error(err)
	}
	r.shell(own, "git config --unset remote.origin.uploadpack")
	if _, err := r.Push(t.Context(), own, "origin", "main", false); err != nil {
		t.Error(err)
	}
	r.shell(home+"/link", "rm .git; "+with+"git -c user.name=T -c user.email=t@example.com commit -q --allow-empty -m x; git branch -M main")
	if _, err := r.Push(t.Context(), home+"/link", "origin", "main", false); err != nil {
		t.Error(err)
	}
}
