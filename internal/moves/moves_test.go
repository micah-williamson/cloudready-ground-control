package moves

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/private"
)

// All of this is only done in folders that are made for it.

var all = []string{"shop", "api", "app.git"}

const (
	stopAfter = "OUTPOST_TEST_STOP_AFTER"
	doing     = "OUTPOST_TEST_DOING"
	world     = "OUTPOST_TEST_WORLD"
	stopped   = 9
)

// TestMain is also the program that is ended in the middle of a move.
func TestMain(m *testing.M) {
	at := os.Getenv(world)
	if at == "" {
		os.Exit(m.Run())
	}
	left, _ := strconv.Atoi(os.Getenv(stopAfter))
	j := (&place{root: at}).journal()
	j.step = func(string) {
		if left--; left == 0 {
			os.Exit(stopped)
		}
	}
	var err error
	switch os.Getenv(doing) {
	case "move":
		var plan Plan
		if plan, err = (&place{root: at}).plan(); err == nil {
			_, err = j.Move(context.Background(), plan, all, "")
		}
	case "undo":
		var past []Record
		if past, err = j.Past(); err == nil {
			_, err = j.Undo(context.Background(), past[0].ID)
		}
	case "recover":
		_, err = j.Recover(context.Background())
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	os.Exit(0)
}

// place is a folder with projects, made for one test.
type place struct {
	t    *testing.T
	root string
}

func (p *place) dev(names ...string) string {
	return filepath.Join(append([]string{p.root, "dev"}, names...)...)
}
func (p *place) new(names ...string) string {
	return filepath.Join(append([]string{p.root, "new"}, names...)...)
}

// journal settles into a file, which says where the product is.
func (p *place) journal() Journal {
	return Journal{File: filepath.Join(p.root, "outpost", "moves.json"), Settle: func(r Record) error {
		return os.WriteFile(filepath.Join(p.root, "outpost", "folder"), []byte(r.To), 0o600)
	}}
}

func (p *place) settled() string {
	data, _ := os.ReadFile(filepath.Join(p.root, "outpost", "folder"))
	return string(data)
}

func (p *place) plan() (Plan, error) {
	return Look(context.Background(), p.dev(), p.new(), Product{ID: "product_1", Name: "Shop", Worked: []string{p.dev("shop"), p.dev("api", "src"), p.dev("app-main")}},
		[]Product{{ID: "product_2", Name: "Garden", Worked: []string{p.dev("garden", "src")}}})
}

func (p *place) git(dir string, arguments ...string) string {
	p.t.Helper()
	os.MkdirAll(dir, 0o755)
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "protocol.file.allow=always", "-c", "init.defaultBranch=main"}, arguments...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		p.t.Fatalf("git %v in %s: %s", arguments, dir, out)
	}
	return string(out)
}

func (p *place) write(path, text string) {
	p.t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *place) repository(path string) string {
	p.t.Helper()
	p.git(path, "init", "-q")
	p.write(filepath.Join(path, "a.txt"), "a\n")
	p.git(path, "add", ".")
	p.git(path, "commit", "-q", "-m", "first")
	return path
}

func empty(t *testing.T) *place {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("there is no git")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &place{t, root}
	for _, one := range []string{p.dev(), p.new()} {
		if err := os.Mkdir(one, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := private.Folder(filepath.Join(root, "outpost")); err != nil {
		t.Fatal(err)
	}
	return p
}

// projects has a repository with many worktrees: beside it, deeper, in it and elsewhere, one of them locked, and some with changes. Another one has a
// submodule, and one is bare. The last two are of nobody and of another product.
func projects(t *testing.T, worktrees int) *place {
	p := empty(t)
	shop := p.repository(p.dev("shop"))
	for i := range worktrees {
		p.git(shop, "worktree", "add", "-q", p.dev(fmt.Sprintf("shop-%02d", i)))
	}
	p.git(shop, "worktree", "add", "-q", p.dev("clients", "deep"))
	p.git(shop, "worktree", "add", "-q", filepath.Join(shop, ".claude", "worktrees", "inner"))
	p.git(shop, "worktree", "add", "-q", filepath.Join(p.root, "elsewhere", "far"))
	p.git(shop, "worktree", "lock", p.dev("shop-00"))
	p.write(p.dev("shop-01", "a.txt"), "changed\n")
	p.write(p.dev("shop-01", "new.txt"), "new\n")
	p.git(p.dev("shop-01"), "add", "new.txt")
	p.write(filepath.Join(shop, "a.txt"), "changed too\n")
	p.write(filepath.Join(shop, "node_modules", "tool", "run"), "")
	os.Symlink(filepath.Join("..", "tool", "run"), filepath.Join(shop, "node_modules", "run")) // Windows can refuse links
	os.Symlink(filepath.Join("..", "shop", "a.txt"), p.dev("shop-01", "beside"))

	part := p.repository(filepath.Join(p.root, "elsewhere", "part"))
	api := p.repository(p.dev("api"))
	p.git(api, "submodule", "add", "-q", part, "part")
	p.git(api, "commit", "-q", "-m", "part")
	p.git(api, "worktree", "add", "-q", p.dev("api-next"))
	p.git(p.dev("api-next"), "submodule", "update", "-q", "--init")

	p.git(p.root, "clone", "-q", "--bare", part, p.dev("app.git"))
	p.git(p.dev("app.git"), "worktree", "add", "-q", p.dev("app-main"), "main")

	p.repository(p.dev("garden"))
	p.write(p.dev("notes", "today.txt"), "")
	return p
}

// state is what Git says about each project, wherever it is now, and which files there are.
func (p *place) state() map[string]string {
	p.t.Helper()
	is := map[string]string{}
	for _, base := range []string{p.dev(), p.new(), filepath.Join(p.root, "elsewhere")} {
		filepath.WalkDir(base, func(path string, e os.DirEntry, err error) error {
			if err != nil {
				p.t.Fatal(err)
			}
			name, _ := filepath.Rel(base, path)
			if filepath.Ext(path) == ".git" && e.IsDir() && name != ".git" && filepath.Base(path) != ".git" {
				is[name] = "bare: " + p.git(path, "log", "--oneline", "--all")
				return filepath.SkipDir
			}
			if e.Name() != ".git" {
				if info, err := os.Stat(path); err != nil || !info.IsDir() {
					is[name] = fmt.Sprint(err == nil)
				}
				return nil
			}
			at := filepath.Dir(path)
			is[name] = p.git(at, "status", "-b", "--porcelain") + p.git(at, "log", "--oneline", "-3") + p.git(at, "diff", "HEAD")
			if e.IsDir() {
				list := p.git(at, "worktree", "list", "--porcelain")
				if strings.Contains(list, "prunable") {
					p.t.Errorf("%s lost a worktree:\n%s", at, list)
				}
				p.git(at, "fsck", "--connectivity-only")
				is[name] += fmt.Sprint(strings.Count(list, "worktree "), strings.Count(list, "locked"))
				return filepath.SkipDir
			}
			return nil
		})
	}
	return is
}

// same fails when Git says something else than before, or when a project isn't where it should be.
func (p *place) same(before map[string]string, moved bool) {
	p.t.Helper()
	now := p.state()
	if !maps.Equal(before, now) {
		for name := range before {
			if before[name] != now[name] {
				p.t.Errorf("%s was\n%s\nand is\n%s", name, before[name], now[name])
			}
		}
		for name := range now {
			if _, was := before[name]; !was {
				p.t.Errorf("%s is new", name)
			}
		}
	}
	for _, name := range []string{"shop", "shop-00", "clients/deep", "api", "api-next", "app.git", "app-main"} {
		_, here := os.Stat(p.dev(filepath.FromSlash(name)))
		_, there := os.Stat(p.new(filepath.FromSlash(name)))
		if (here == nil) == moved || (there == nil) != moved {
			p.t.Errorf("%s: moved is %v, but here %v, there %v", name, moved, here, there)
		}
	}
	for _, name := range []string{"garden", "notes"} {
		if _, err := os.Stat(p.dev(name)); err != nil {
			p.t.Error(err)
		}
	}
	entries, _ := os.ReadDir(p.new())
	if !moved && len(entries) > 0 {
		p.t.Errorf("left behind: %v", entries)
	}
	if k, err := p.journal().read(); err != nil || k.Now != nil {
		p.t.Errorf("%+v %v", k.Now, err)
	}
}

func (p *place) must(plan Plan, ids ...string) Record {
	p.t.Helper()
	r, err := p.journal().Move(p.t.Context(), plan, ids, "")
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func (p *place) planned() Plan {
	p.t.Helper()
	plan, err := p.plan()
	if err != nil {
		p.t.Fatal(err)
	}
	return plan
}

func TestThePlan(t *testing.T) {
	p := projects(t, 3)
	p.repository(p.dev("Shop!"))
	p.repository(filepath.Join(p.root, "elsewhere", "main"))
	p.git(filepath.Join(p.root, "elsewhere", "main"), "worktree", "add", "-q", p.dev("lonely"))
	p.write(p.dev("broken", ".git"), "gitdir: /nowhere\n")
	plan := p.planned()
	var said []string
	for _, one := range plan.Projects {
		said = append(said, fmt.Sprintf("%s %v %d: %s", one.ID, one.Chosen, len(one.Folders), one.About()))
	}
	want := []string{
		"api true 2: with 1 worktree", "app.git true 2: with 1 worktree", "shop true 5: with 5 worktrees", "Shop! true 1: ",
		"garden false 1: Seems to belong to Garden", "notes false 1: Not sure whose this is",
	}
	if !slices.Equal(said, want) {
		t.Errorf("%q", said)
	}
	if len(plan.Stay) != 2 || plan.Stay[0].Name != "broken" || plan.Stay[1].Name != "lonely" || !strings.Contains(plan.Stay[1].Why, "its repository isn’t in") || plan.Cant != "" {
		t.Errorf("%+v %q", plan.Stay, plan.Cant)
	}

	// Two products worked in it, so nobody is sure
	of, chosen := whose(Project{ID: "shop", Folders: []string{"/dev/shop"}}, []Product{{Name: "Shop", Worked: []string{"/dev/shop"}}, {Name: "Garden", Worked: []string{"/dev/shop/x"}}})
	if chosen || len(of) != 2 {
		t.Error(of, chosen)
	}
	// Nothing comes along into a project, or when all of the folder is one
	for _, one := range [][2]string{{p.dev(), p.dev("shop")}, {p.dev("shop"), p.new()}} {
		if plan, err := Look(t.Context(), one[0], one[1], Product{}, nil); err != nil || len(plan.Projects) > 0 {
			t.Error(plan, err)
		}
	}
}

func TestMoveAndUndo(t *testing.T) {
	p := projects(t, 30)
	before := p.state()
	r := p.must(p.planned(), all...)
	p.same(before, true)
	if p.settled() != p.new() || r.Where(p.dev("shop-07", "x")) != p.new("shop-07", "x") || r.Where(p.dev("garden")) != p.dev("garden") {
		t.Error(p.settled())
	}

	// A worktree that is new since then comes back with its repository, and one that is gone is no reason to stop. Others stay
	p.git(p.new("shop"), "worktree", "add", "-q", p.new("shop-later"))
	p.git(p.new("shop"), "worktree", "remove", p.new("shop-05"))
	p.repository(p.new("cloned"))
	if _, err := p.journal().Undo(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	p.git(p.dev("shop"), "worktree", "remove", p.dev("shop-later"))
	p.git(p.dev("shop"), "worktree", "add", "-q", p.dev("shop-05"), "shop-05")
	if err := os.RemoveAll(p.new("cloned")); err != nil { // it stayed there
		t.Fatal(err)
	}
	p.same(before, false)
	if past, _ := p.journal().Past(); len(past) > 0 || p.settled() != p.dev() {
		t.Error(past, p.settled())
	}
	if _, err := p.journal().Undo(t.Context(), r.ID); err == nil {
		t.Error("undone twice")
	}
}

// run does something in a program of its own, that ends after some steps. It says whether it was ended.
func (p *place) run(what string, steps int) bool {
	p.t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Dir = p.root
	cmd.Env = append(os.Environ(), world+"="+p.root, doing+"="+what, stopAfter+"="+strconv.Itoa(steps))
	out, err := cmd.CombinedOutput()
	if ended, ok := errors.AsType[*exec.ExitError](err); ok && ended.ExitCode() == stopped {
		return true
	}
	if err != nil {
		p.t.Fatalf("%s: %v: %s", what, err, out)
	}
	return false
}

// Whatever was going on when the program ended, the next start puts all of it in one of the two places.
func TestStoppedAfterEachStep(t *testing.T) {
	p := projects(t, 2)
	before := p.state()
	isMoved := func() bool { _, err := os.Stat(p.new("shop")); return err == nil }
	steps := 0
	for _, what := range []string{"move", "undo"} {
		for n := 1; ; n++ {
			if isMoved() != (what == "undo") { // the last one was finished instead of taken back
				if what == "move" {
					p.run("undo", 0)
				} else {
					p.run("move", 0)
				}
			}
			ended := p.run(what, n)
			if ended {
				steps++
				// It can be ended once more while it recovers
				p.run("recover", n%7+1)
				p.run("recover", 0)
			}
			p.same(before, isMoved())
			if want := p.dev(); p.settled() != "" {
				if isMoved() {
					want = p.new()
				}
				if p.settled() != want {
					t.Errorf("settled in %s", p.settled())
				}
			}
			if t.Failed() {
				t.Fatalf("%s, stopped after step %d", what, n)
			}
			if !ended {
				break
			}
		}
	}
	if steps < 40 {
		t.Errorf("only %d steps", steps)
	}
	t.Logf("stopped after %d steps", steps)
}

func TestInTheWay(t *testing.T) {
	p := projects(t, 2)
	refused := func(why string, ids ...string) {
		t.Helper()
		before := p.state()
		_, err := p.journal().Move(t.Context(), p.planned(), ids, "")
		if err == nil || !strings.Contains(strings.Join(Reasons(err), "\n"), why) {
			t.Errorf("%q isn't in %v", why, err)
		}
		p.same(before, false)
	}
	// A file that is there in the new place
	p.write(p.new("shop-01"), "mine")
	_, err := p.journal().Move(t.Context(), p.planned(), all, "")
	if data, _ := os.ReadFile(p.new("shop-01")); len(Reasons(err)) != 1 || !strings.Contains(Reasons(err)[0], "something in") || string(data) != "mine" {
		t.Error(err)
	}
	os.Remove(p.new("shop-01"))

	// Repositories that take from each other
	p.git(p.root, "clone", "-q", "--shared", p.dev("shop"), p.dev("borrows"))
	refused("The Git settings of", "shop")
	os.RemoveAll(p.dev("borrows"))

	// A locked worktree on a disk that isn't there
	far := filepath.Join(p.root, "elsewhere", "far")
	p.git(p.dev("shop"), "worktree", "lock", far)
	os.Rename(far, far+"-away")
	_, err = p.journal().Move(t.Context(), p.planned(), all, "")
	if len(Reasons(err)) != 1 || !strings.Contains(Reasons(err)[0], "locked worktree") {
		t.Error(err)
	}
	os.Rename(far+"-away", far)
	p.git(p.dev("shop"), "worktree", "unlock", far)

	// A folder that isn't a worktree, and that Git would make one
	mine := filepath.Join(p.root, "elsewhere", "mine")
	p.write(filepath.Join(mine, "a.txt"), "")
	name := p.dev("shop", ".git", "worktrees", "shop-01", "gitdir")
	was, _ := os.ReadFile(name)
	p.write(name, filepath.Join(mine, ".git")+"\n")
	if _, err := p.journal().Move(t.Context(), p.planned(), all, ""); !strings.Contains(strings.Join(Reasons(err), ""), "doesn’t lead back") {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(mine, ".git")); err == nil {
		t.Error("it was changed")
	}
	p.write(name, string(was))
	os.RemoveAll(mine)

	if runtime.GOOS != "windows" {
		link := func(from, to, why string, ids ...string) {
			t.Helper()
			if err := os.Symlink(to, from); err != nil {
				t.Fatal(err)
			}
			refused(why, ids...)
			os.Remove(from)
		}
		link(p.dev("garden", "to"), filepath.Join("..", "shop", "a.txt"), "The link", "shop") // from beside it into a project
		link(p.dev("shop", "to"), filepath.Join("..", "garden", "a.txt"), "The link", "shop") // from a project to beside it
		link(p.dev("shop", "to"), p.dev("shop-01", "a.txt"), "The link", "shop")              // within the same, by the full path
		link(p.dev("garden", "to"), p.dev("shop"), "The link", "shop")                        //
		os.Symlink(filepath.Join("..", "dev", "shop"), p.new("to"))                           // from the new folder
		if _, err := p.journal().Move(t.Context(), p.planned(), all, ""); len(Reasons(err)) != 1 {
			t.Error(err)
		}
		os.Remove(p.new("to"))
		os.Symlink(p.dev("garden"), p.dev("shop", "fine"))                                        // still leads there
		os.Symlink("nowhere", p.dev("shop", "dead"))                                              // was dead before
		os.Symlink(filepath.Join("..", "garden"), p.dev("shop", "node_modules", "other-is-dead")) // leads to shop/garden
	}
	p.must(p.planned(), all...)
}

func TestOpenPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses the move itself")
	}
	p := projects(t, 2)
	before := p.state()
	works := func(dir string, name string, arguments ...string) {
		t.Helper()
		cmd := exec.Command(name, arguments...)
		cmd.Dir = dir
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { cmd.Process.Kill(); cmd.Wait() }()
		for range 100 { // until it has the file open
			if _, err := p.journal().Move(t.Context(), p.planned(), all, ""); err != nil {
				if !strings.Contains(strings.Join(Reasons(err), ""), "is open in shop-01.") {
					t.Error(err)
				}
				return
			}
			past, _ := p.journal().Past()
			if _, err := p.journal().Undo(t.Context(), past[0].ID); err != nil {
				return
			}
		}
		t.Error("it wasn't noticed")
	}
	works(p.dev("shop-01"), "sleep", "60")
	p.same(before, false)
	works(p.root, "tail", "-f", p.dev("shop-01", "a.txt"))
	p.same(before, false)
}

func TestAnotherDisk(t *testing.T) {
	other, err := os.MkdirTemp("/dev/shm", "outpost-moves-")
	if err != nil {
		t.Skip("there is no second disk")
	}
	defer os.RemoveAll(other)
	p := projects(t, 2)
	if here, _ := disk(p.root); here == func() string { d, _ := disk(other); return d }() {
		t.Skip("it is the same disk")
	}
	before := p.state()
	plan, err := Look(t.Context(), p.dev(), other, Product{Name: "Shop"}, nil)
	if err != nil || !strings.Contains(plan.Cant, "another disk") {
		t.Fatal(plan.Cant, err)
	}
	for _, cant := range []string{plan.Cant, ""} { // the second time only the look at the folders can say it
		plan.Cant = cant
		if _, err := p.journal().Move(t.Context(), plan, all, ""); err == nil || !strings.Contains(strings.Join(Reasons(err), ""), "another disk") {
			t.Error(err)
		}
	}
	if err := rename(p.dev("shop"), filepath.Join(other, "shop")); err == nil {
		t.Error("it was copied")
	}
	p.same(before, false)
}

func TestNothingIsReplaced(t *testing.T) {
	p := empty(t)
	os.MkdirAll(p.dev("a"), 0o755)
	os.MkdirAll(p.new("a"), 0o755)
	if err := rename(p.dev("a"), p.new("a")); err == nil {
		t.Error("an empty folder was replaced")
	}
}

// An agent can still be at work in the shared folder, and put something else in the place of what was looked at.
func TestAnotherFolderIsNotMoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights there")
	}
	p := empty(t)
	from, to := p.dev("clients", "shop"), p.new("shop")
	os.MkdirAll(from, 0o755)
	os.MkdirAll(p.new(), 0o755)
	is, err := identity(from)
	if err != nil {
		t.Fatal(err)
	}
	f := Folder{Path: "shop", Is: is}
	if err := f.same(from, to); err != nil {
		t.Error(err)
	}
	os.Rename(p.dev("clients"), p.dev("before"))
	os.Symlink(p.dev("before"), p.dev("clients"))
	if f.same(from, to) == nil {
		t.Error("it is moved through a link")
	}
	os.Remove(p.dev("clients"))
	os.MkdirAll(from, 0o755)
	if f.same(from, to) == nil {
		t.Error("another folder is moved")
	}
}

// When one can't move after all, those before it go back.
func TestHalfWay(t *testing.T) {
	p := projects(t, 2)
	before := p.state()
	j := p.journal()
	count := 0
	j.step = func(what string) {
		if count++; what == "moved" {
			p.write(p.new("shop-01"), "someone else")
			j.step = nil
		}
	}
	if _, err := j.Move(t.Context(), p.planned(), all, ""); err == nil {
		t.Error("moved")
	}
	os.Remove(p.new("shop-01"))
	p.same(before, false)

	// The settings can't be written
	j = p.journal()
	j.Settle = func(Record) error { return errors.New("no") }
	if _, err := j.Move(t.Context(), p.planned(), all, ""); err == nil {
		t.Error("moved")
	}
	p.same(before, false)

	// Something took the old place meanwhile. It stays, nothing is lost, and it goes on once that is away
	j.Settle = func(Record) error { p.write(p.dev("shop"), "someone else"); return errors.New("no") }
	if _, err := j.Move(t.Context(), p.planned(), all, ""); err == nil {
		t.Error("moved")
	}
	if left, err := j.Unfinished(); left == nil || err != nil {
		t.Fatal(left, err)
	}
	if said := p.git(p.dev("shop-01"), "status", "--porcelain"); !strings.Contains(said, "new.txt") { // its repository is still in the new place
		t.Error(said)
	}
	if _, err := j.Move(t.Context(), Plan{From: p.dev(), To: p.new()}, all, ""); err == nil {
		t.Error("a second one")
	}
	if _, err := j.Recover(t.Context()); err == nil {
		t.Error("recovered")
	}
	if data, _ := os.ReadFile(p.dev("shop")); string(data) != "someone else" {
		t.Error("it was replaced")
	}
	os.Remove(p.dev("shop"))
	if r, err := j.Recover(t.Context()); err != nil || r == nil {
		t.Fatal(r, err)
	}
	p.same(before, false)
}

func TestTheListChanged(t *testing.T) {
	p := projects(t, 2)
	plan := p.planned()
	p.git(p.dev("shop"), "worktree", "add", "-q", p.dev("shop-new"))
	for _, ids := range [][]string{{"shop"}, {"nothing"}, {"api", "api"}, nil} {
		if _, err := p.journal().Move(t.Context(), plan, ids, ""); err == nil {
			t.Errorf("moved %v", ids)
		}
	}
	if _, err := os.Stat(p.dev("api")); err != nil {
		t.Error(err)
	}
}
