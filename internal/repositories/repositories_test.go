package repositories

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "protocol.file.allow=always", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, p, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func repository(t *testing.T, dir string) string {
	t.Helper()
	git(t, dir, "init", "-q")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	return dir
}

func folder(t *testing.T) (home, dev string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git here")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dev = filepath.Join(home, "dev")
	os.Mkdir(dev, 0o755)
	return home, dev
}

func TestFind(t *testing.T) {
	home, dev := folder(t)
	at := func(p string) string { return filepath.Join(dev, filepath.FromSlash(p)) }
	shop := repository(t, at("shop"))
	repository(t, at("a/b/c/d/deep"))
	repository(t, at("shop/node_modules/part"))
	outside := repository(t, filepath.Join(home, "elsewhere"))
	git(t, shop, "worktree", "add", "-q", at("fix"))
	git(t, shop, "worktree", "add", "-q", at("shop/.claude/worktrees/inside"))
	git(t, outside, "worktree", "add", "-q", at("tree"))
	git(t, shop, "submodule", "add", "-q", "--name", "lib/part", filepath.Join(home, "elsewhere"), "part")
	git(t, dev, "init", "-q", "--bare", "server.git")
	write(t, filepath.Join(home, ".ssh", "id"), "SECRET")
	write(t, at("login/.git"), "gitdir: "+filepath.Join(home, ".ssh"))
	write(t, at("copy/.git"), "gitdir: "+filepath.Join(outside, ".git"))
	write(t, at("empty/.git/x"), "")
	os.Symlink(filepath.Join(home, "elsewhere"), at("link"))

	found, err := Find(t.Context(), dev)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, p := range found.Places {
		rel, _ := filepath.Rel(dev, p.Path)
		common, _ := filepath.Rel(home, p.Common)
		if p.Common == "" {
			common = ""
		}
		got = append(got, fmt.Sprintf("%s %s %v %v", filepath.ToSlash(rel), filepath.ToSlash(common), p.Worktree, p.Broken == nil))
	}
	want := []string{"a/b/c/d/deep dev/a/b/c/d/deep/.git false true", "copy  false false", "empty dev/empty/.git false false", "fix dev/shop/.git true true", "login  false false", "shop dev/shop/.git false true",
		"shop/.claude/worktrees/inside dev/shop/.git true true", "shop/part dev/shop/.git/modules/lib/part false true", "tree elsewhere/.git true true"}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	paths, err := Paths(t.Context(), dev)
	if want := []string{at("a/b/c/d/deep"), at("shop"), at("shop/part")}; err != nil || !slices.Equal(paths, want) {
		t.Errorf("the repositories are %q, %v, and not %q", paths, err, want)
	}
	if len(found.Bare) != 1 || found.Bare[0] != at("server.git") {
		t.Error("bare:", found.Bare)
	}

	// Worktrees that were made since
	git(t, shop, "worktree", "add", "-q", at("later"))
	git(t, outside, "worktree", "add", "-q", at("shop/other"))
	write(t, at("later/a/b"), "")
	repository(t, at("new"))
	for p, common := range map[string]string{"shop": "dev/shop/.git", "later/a": "dev/shop/.git", "a/b/c/d/deep": "dev/a/b/c/d/deep/.git", "shop/other": "elsewhere/.git", "tree": "elsewhere/.git"} {
		if one, err := found.Of(at(p)); err != nil || one.Common != filepath.Join(home, filepath.FromSlash(common)) {
			t.Error(p, one, err)
		}
	}
	for _, p := range []string{"new", "login", "a/b", ".", "link", "empty"} {
		if one, err := found.Of(at(p)); err == nil {
			t.Error(p, "is", one)
		}
	}
}

// The other side says no, or says something else.
func TestMadeUpWorktrees(t *testing.T) {
	home, dev := folder(t)
	other := repository(t, filepath.Join(home, "other"))
	shop := repository(t, filepath.Join(dev, "shop"))
	tree := filepath.Join(dev, "tree")
	git(t, shop, "worktree", "add", "-q", tree)
	if p, err := At(tree); err != nil || !p.Worktree {
		t.Fatal(p, err)
	}
	// Git would take the configuration from there
	write(t, filepath.Join(shop, ".git", "worktrees", "tree", "commondir"), filepath.Join(other, ".git"))
	if p, err := At(tree); err == nil || p.Common != "" {
		t.Error("another folder for the configuration:", p)
	}
	fake := filepath.Join(dev, "fake")
	git(t, other, "worktree", "add", "-q", filepath.Join(home, "real"))
	write(t, filepath.Join(fake, ".git"), "gitdir: "+filepath.Join(other, ".git", "worktrees", "real"))
	if p, err := At(fake); err == nil || p.Common != "" {
		t.Error("a worktree of someone else:", p)
	}
}

// An agent could do each of these, and the next one could change what wasn't found.
func TestNothingCanBeHidden(t *testing.T) {
	_, dev := folder(t)
	group := filepath.Join(dev, "group")
	repository(t, filepath.Join(group, "shop"))
	server := filepath.Join(group, "server.git")
	git(t, dev, "init", "-q", "--bare", server)
	look := func(what string, bare ...string) {
		t.Helper()
		found, err := Find(t.Context(), dev)
		if err != nil || len(found.Places) == 0 || found.Places[len(found.Places)-1].Path != filepath.Join(group, "shop") || !slices.Equal(found.Bare, bare) {
			t.Errorf("%s: %+v, %v", what, found, err)
		}
	}
	look("as it was", server)
	os.Rename(filepath.Join(server, "HEAD"), filepath.Join(server, "H"))
	look("without HEAD", server)
	write(t, filepath.Join(group, "HEAD"), "x")
	write(t, filepath.Join(group, "config"), "")
	os.Mkdir(filepath.Join(group, "objects"), 0o755)
	os.Mkdir(filepath.Join(group, "refs"), 0o755)
	look("in what looks like a repository", group, server)
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	for _, mode := range []os.FileMode{0, 0o300, 0o400} {
		os.Chmod(group, mode)
		_, err := Find(t.Context(), dev)
		os.Chmod(group, 0o755)
		if err == nil || !strings.Contains(err.Error(), group) {
			t.Errorf("closed with %o: %v", mode, err)
		}
	}
}

func TestLimits(t *testing.T) {
	_, dev := folder(t)
	for i := range most {
		os.MkdirAll(filepath.Join(dev, fmt.Sprint("r", i), ".git"), 0o755)
	}
	begin := time.Now()
	if found, err := Find(t.Context(), dev); err != nil || len(found.Places) != most {
		t.Error(len(found.Places), err)
	}
	t.Log(most, "repositories in", time.Since(begin))
	os.MkdirAll(filepath.Join(dev, "one-more", ".git"), 0o755)
	if _, err := Find(t.Context(), dev); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Error("no limit:", err)
	}
	if _, err := Find(t.Context(), filepath.Join(dev, "missing")); err == nil {
		t.Error("a folder that isn't there")
	}
}

func TestOnlyWhatIsInTheFolder(t *testing.T) {
	_, dev := folder(t)
	shop, inside := repository(t, filepath.Join(dev, "shop")), filepath.Join(dev, "products")
	kept := repository(t, filepath.Join(inside, "blog"))
	git(t, shop, "worktree", "add", "-q", "-b", "one", filepath.Join(inside, "shop-one"))
	git(t, kept, "worktree", "add", "-q", "-b", "two", filepath.Join(inside, "blog-two"))
	all, err := Find(t.Context(), inside)
	if err != nil {
		t.Fatal(err)
	}
	only := all.Only()
	for i, p := range only.Places {
		out := filepath.Base(p.Path) == "shop-one"
		if (p.Broken != nil) != out || (p.Common == "" && p.Git == "") != out {
			t.Errorf("%+v", p)
		}
		if all.Places[i].Broken != nil {
			t.Error("it changed what was found")
		}
	}
	if len(only.Places) != 3 {
		t.Errorf("%+v", only.Places)
	}
}

func TestTogether(t *testing.T) {
	_, dev := folder(t)
	shop := repository(t, filepath.Join(dev, "shop"))
	beside, inside := filepath.Join(dev, "shop-fix"), filepath.Join(shop, "trees", "one")
	git(t, shop, "worktree", "add", "-q", beside)
	git(t, shop, "worktree", "add", "-q", inside)
	blog := repository(t, filepath.Join(dev, "blog"))
	plain := filepath.Join(dev, "plain", "deep")
	os.MkdirAll(plain, 0o755)
	os.Mkdir(filepath.Join(blog, "posts"), 0o755)
	broken := filepath.Join(dev, "broken")
	os.Mkdir(broken, 0o755)
	os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: "+filepath.Join(shop, ".git", "worktrees", "shop-fix")+"\n"), 0o644)
	// A project that runs a program as soon as Git looks at it
	ran := filepath.Join(dev, "ran")
	for _, setting := range []string{"core.fsmonitor", "core.sshCommand", "core.pager"} {
		git(t, blog, "config", setting, "touch '"+ran+"'")
	}
	os.WriteFile(filepath.Join(blog, ".git", "hooks", "post-checkout"), []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o755)
	for path, want := range map[string][]string{
		shop: {shop, beside, inside}, inside: {shop, beside, inside}, beside: {shop, beside, inside}, filepath.Join(blog, "posts"): {blog}, plain: nil,
	} {
		if got, err := Together(t.Context(), dev, path); err != nil || !slices.Equal(got, sorted(want)) {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}
	for _, path := range []string{broken} {
		if got, err := Together(t.Context(), dev, path); err == nil {
			t.Errorf("%s: %q", path, got)
		}
	}
	// A worktree whose repository is elsewhere isn't sure
	if got, err := Together(t.Context(), beside, beside); err == nil {
		t.Errorf("%q", got)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a program of a project ran")
	}
}

func sorted(all []string) []string {
	slices.Sort(all)
	return all
}

func TestIn(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(root, "settings")
	if err := os.MkdirAll(filepath.Join(settings, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{settings: true, filepath.Join(settings, "deep"): true, filepath.Join(settings, "none", "yet"): true, root: false, settings + "2": false} {
		if In(path, settings) != want {
			t.Error(path, !want)
		}
	}
	// Another name for the same folder, as "Settings" is on macOS and Windows
	other := filepath.Join(root, "Settings")
	if _, err := os.Stat(other); err != nil {
		if err := os.Symlink(settings, other); err != nil {
			t.Skip(err)
		}
	}
	if !In(filepath.Join(other, "deep"), settings) || !In(filepath.Join(other, "none"), settings) {
		t.Error("the same folder with another name isn't found")
	}
}
