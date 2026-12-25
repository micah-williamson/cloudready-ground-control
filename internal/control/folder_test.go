package control_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// dirs makes folders in the folder of the agents, and gives them without links, as an agent gets them.
func (r *trial) dirs(names ...string) (made []string) {
	r.t.Helper()
	for _, name := range names {
		path := filepath.Join(r.folder, filepath.FromSlash(name))
		if err := os.MkdirAll(path, 0o700); err != nil {
			r.t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			r.t.Fatal(err)
		}
		made = append(made, real)
	}
	return made
}

// starts gives where the agent of the nth start was started, and ends it.
func (r *trial) starts(n int) (*fake.Agent, string) {
	r.t.Helper()
	before := r.runner.Count()
	r.server.Send(start(n))
	a := r.runner.Agent(r.t, before+1)
	if a.Job.Folder != r.folder {
		r.t.Errorf("it can open %s", a.Job.Folder)
	}
	return a, a.Job.Project
}

func (r *trial) stops(n int) {
	r.t.Helper()
	r.server.Send(protocol.Stop{Start: start(n).Start})
	fake.Eventually(r.t, "it stopped", func() bool { return len(r.Look().Agents) == 0 })
}

// again starts Outpost anew, for the nth connection. The one before has to be there already, or nobody knows which of them is the nth.
func (r *trial) again(connection int) {
	r.t.Helper()
	r.quit()
	r.run()
	r.server.Connected(connection)
}

// Without the sandbox, an agent of the person can work outside of the folder. The next one starts in there all the same.
func TestAnAgentThatWorksElsewhere(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Sandbox = protocol.SandboxOff })
	r.server.Connected(1)
	docs := r.dirs("docs")[0]
	outside := filepath.Dir(r.folder)
	a, _ := r.starts(1)
	for _, path := range []string{docs, outside} {
		if err := a.Host.Project(path); err != nil {
			t.Fatal(err)
		}
	}
	fake.Eventually(t, "the menu says it", func() bool {
		agents := r.Look().Agents
		return len(agents) == 1 && agents[0].Folder == settings.Show(outside)
	})
	for _, path := range []string{"docs", "", filepath.Join(outside, "nowhere")} {
		if err := a.Host.Project(path); err == nil {
			t.Errorf("%q was taken", path)
		}
	}
	remembered := func(path string) string { // as it is in JSON, where each \ of Windows is two
		text, _ := json.Marshal(path)
		return `"path":` + string(text)
	}
	if known, err := os.ReadFile(r.store.Projects()); err != nil || !strings.Contains(string(known), remembered(docs)) || strings.Contains(string(known), remembered(outside)) {
		t.Errorf("for the next agent, this is remembered: %s %v", known, err)
	}
	// What it started with counts, also after the sandbox was turned on
	if err := r.Change("the sandbox", func(s *settings.Settings) error { return s.SetSandbox("on") }); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(2) // it says hello with the new settings
	if err := a.Host.Project(outside); err != nil {
		t.Error(err)
	}
	r.stops(1)
	if a, at := r.starts(2); at != docs {
		t.Errorf("in %s", at)
	} else if err := a.Host.Project(outside); err == nil {
		t.Error("the new one can work outside of the folder")
	}
}

func TestWhereAnAgentStarts(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	made := r.dirs("app", "clients/shop", "old/shop", "docs")
	app, shop, old, docs := made[0], made[1], made[2], made[3]
	found := []string{app, shop}
	r.repositories = func(context.Context, string) ([]string, error) { return found, nil }
	r.again(2)

	// The only repository with the name of the product, however it is written
	a, at := r.starts(1)
	if at != shop {
		t.Errorf("in %s", at)
	}
	r.stops(1)
	found = []string{app, shop, old}
	if a, at = r.starts(2); at != r.folder {
		t.Errorf("there are two of that name, and it starts in %s", at)
	}

	// Where the agent says that it works is where the next one starts, also after Outpost was started again.
	if err := a.Host.Project(docs); err != nil {
		t.Fatal(err)
	}
	fake.Eventually(t, "the menu says it", func() bool {
		agents := r.Look().Agents
		return len(agents) == 1 && agents[0].Folder == filepath.Join("~", "shop", "docs")
	})
	outside := filepath.Dir(r.folder)
	file := filepath.Join(app, "file")
	os.WriteFile(file, nil, 0o600)
	bad := []string{outside, filepath.Join(r.folder, ".."), "docs", "", file, filepath.Join(r.folder, "nowhere"), r.store.Folder}
	if runtime.GOOS != "windows" {
		link := filepath.Join(r.folder, "out")
		os.Symlink(outside, link)
		bad = append(bad, link)
	}
	for _, path := range bad {
		if err := a.Host.Project(path); err == nil {
			t.Errorf("%q was taken", path)
		}
	}
	r.stops(2)
	r.again(3)
	if _, at = r.starts(3); at != docs {
		t.Errorf("in %s", at)
	}
	r.stops(3)

	// What isn't in the folder any more counts for nothing, and neither does what someone wrote into the file.
	found = []string{app, shop}
	for i, path := range []string{outside, string(filepath.Separator), filepath.Join(r.folder, "nowhere")} {
		r.quit()
		data := `[{"product":"prod_shop","path":` + quoted(path) + `}]`
		if err := private.Write(r.store.Projects(), []byte(data)); err != nil {
			t.Fatal(err)
		}
		r.again(4 + i)
		if _, at = r.starts(4 + i); at != shop {
			t.Errorf("%q: in %s", path, at)
		}
		r.stops(4 + i)
	}
	// A broken file is thrown away.
	r.quit()
	private.Write(r.store.Projects(), []byte(`[{"product":`))
	r.again(7)
	if _, at = r.starts(7); at != shop || !strings.Contains(r.log(), "list of projects was broken") {
		t.Errorf("in %s\n%s", at, r.log())
	}
}

func quoted(path string) string { return `"` + strings.ReplaceAll(path, `\`, `\\`) + `"` }

func TestWhenTheRepositoriesCannotBeListed(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.repositories = func(context.Context, string) ([]string, error) { return nil, errors.New("too many") }
	r.again(2)
	if _, at := r.starts(1); at != r.folder {
		t.Errorf("in %s", at)
	}
}

// picks has the folder question of the system give each of these in turn, and keeps where it started.
func (r *trial) picks(chosen ...string) *[]string {
	var from []string
	r.pick = func(_ context.Context, prompt, start string) (string, error) {
		from = append(from, start)
		if prompt != "Choose the folder of Shop" || len(from) > len(chosen) {
			r.t.Errorf("asked %q the %d. time", prompt, len(from))
			return "", nil
		}
		return chosen[len(from)-1], nil
	}
	return &from
}

// asks waits until this many questions were on the screen, and gives the last one.
func (r *trial) asks(n int) ask.Question {
	r.t.Helper()
	fake.Eventually(r.t, fmt.Sprintf("question %d", n), func() bool { return len(r.person.Asked()) >= n })
	return r.person.Asked()[n-1]
}

func (r *trial) product(id string) settings.Product {
	r.t.Helper()
	now, err := r.store.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	if p := now.Product(id); p != nil {
		return *p
	}
	return settings.Product{}
}

func TestTheMenuChoosesAFolder(t *testing.T) {
	r := &trial{}
	home := ""
	dirs := func(name string) string { return filepath.Join(home, name) }
	from := new([]string)
	r.pick = func(ctx context.Context, prompt, start string) (string, error) { return "", nil }
	r.set(t, func(s *settings.Settings) {
		home = filepath.Dir(r.folder)
		os.MkdirAll(filepath.Join(home, "blog", "posts"), 0o700)
		os.Mkdir(filepath.Join(home, "work"), 0o700)
		s.Products = append(s.Products, settings.Product{ID: "prod_blog", Name: "Blog", Folder: dirs("blog"), Others: protocol.No})
		from = r.picks(home, dirs("blog/posts"), "", dirs("work"))
	})
	r.server.Connected(1)
	r.ChooseFolder("prod_nothing")
	r.ChooseFolder(fake.Product.ID)
	r.ChooseFolder("prod_blog") // one at a time
	show := func(name string) string { return filepath.Join("~", filepath.FromSlash(name)) }
	if q := r.asks(1); q.Title != "Where are the projects of Shop?" || q.Yes != "Use this folder" || q.Other != "Choose another folder" || q.No != "Later" ||
		!strings.HasPrefix(q.Text, "Its agents see only this folder. No other product can be in it.\n\n"+show("shop")) {
		t.Errorf("%+v", q) // nobody else is in the folder of all, so that is the best one
	}
	// What can't be used is said, and the one before is offered again
	r.person.Answers <- ask.Other
	if q := r.asks(2); !strings.Contains(q.Text, "logins and settings") || !strings.Contains(q.Text, show("shop")) {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Other
	if q := r.asks(3); !strings.Contains(q.Text, show("blog/posts")+" can’t be the folder of Shop: it is in "+show("blog")+", where Blog is. Choose one that is only for Shop.") {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Other // closes the folder question
	r.asks(4)
	r.person.Answers <- ask.Other
	if q := r.asks(5); !strings.HasSuffix(q.Text, "\n\n"+show("work")) {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.No
	fake.Eventually(t, "it is over", func() bool { return r.person.Open() == 0 })
	if p := r.product(fake.Product.ID); p.Folder != "" {
		t.Errorf("changed without a yes: %+v", p)
	}
	if !slices.Equal(*from, []string{r.folder, r.folder, r.folder, r.folder}) {
		t.Error(from)
	}
	r.person.Answers <- ask.Yes
	fake.Eventually(t, "the folder", func() bool { r.ChooseFolder(fake.Product.ID); return r.product(fake.Product.ID).Folder == r.folder })
	if s, _ := r.store.Load(); s.CommonFolder != "" {
		t.Error("the folder of all is still there, with nobody in it")
	}
	fake.Eventually(t, "it says so", func() bool {
		return count(r, protocol.ProductsHere{Products: []protocol.ToldProduct{{Product: fake.Product.ID, Folder: show("shop"), Alone: true, Others: protocol.No},
			{Product: "prod_blog", Folder: show("blog"), Alone: true, Others: protocol.No}}}) == 1
	})
}

func TestWhichFoldersAreSuggested(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	home, _ = filepath.EvalSymlinks(home)
	dev := filepath.Join(home, "dev")
	for _, name := range []string{"shop", "shop-fix", "blog/posts", "notes"} {
		os.MkdirAll(filepath.Join(dev, filepath.FromSlash(name)), 0o700)
	}
	store := settings.Store{Folder: filepath.Join(home, "settings")}
	private.Folder(store.Folder)
	at := func(name string) string { return filepath.Join(dev, filepath.FromSlash(name)) }
	private.Write(store.Projects(), []byte(`[{"product":"a","path":`+quoted(at("shop"))+`},{"product":"b","path":`+quoted(at("blog/posts"))+`},{"product":"d","path":`+quoted(home)+`}]`))
	together := map[string][]string{at("shop"): {at("shop"), at("shop-fix")}, at("blog/posts"): {at("blog")}}
	f := control.Folders{Store: store, Together: func(_ context.Context, folder, path string) ([]string, error) { return together[path], nil }}
	s := settings.Settings{CommonFolder: dev, Products: []settings.Product{{ID: "a", Name: "Shop"}, {ID: "b", Name: "Blog"}, {ID: "c", Name: "../Ünsere Notes!"}, {ID: "d", Name: "CON"}}}
	suggests := func(id string, alone bool) (paths []string) {
		t.Helper()
		for _, one := range f.Suggest(t.Context(), s, id, s.Product(id).Name, alone) {
			if one.New == (one.Says == "") {
				t.Errorf("%+v", one)
			}
			path, _ := filepath.Rel(home, one.Path)
			paths = append(paths, filepath.ToSlash(path))
		}
		return paths
	}
	for id, want := range map[string]string{
		"a": "products/shop",          // it has a worktree beside it, so no folder has all of it
		"b": "dev/blog products/blog", // the repository, and not the folder in it where it worked
		"c": "products/ünsere-notes",  // nobody knows where it worked. Nothing of the name leads anywhere
		"d": "products/con-product",   // what it wrote down is outside of the folder
	} {
		if got := strings.Join(suggests(id, false), " "); got != want {
			t.Errorf("%s: %s", id, got)
		}
	}
	if got := strings.Join(suggests("b", true), " "); got != "products/blog" { // others can't use it while more products are around it
		t.Error(got)
	}
	// The last one in the folder of all, when another product got a folder in it
	all := s.Products
	s.Products = []settings.Product{{ID: "b", Name: "Blog"}, {ID: "x", Name: "Notes", Folder: at("notes")}}
	if got := strings.Join(suggests("b", false), " "); got != "dev/blog products/blog" {
		t.Error(got)
	}
	s.Products = all
	// Something has that name already
	os.MkdirAll(filepath.Join(home, "products", "shop", "old"), 0o700)
	os.MkdirAll(filepath.Join(home, "products", "blog"), 0o700)
	if got := strings.Join(suggests("a", false), " "); got != "products/shop-2" {
		t.Error(got)
	}
	if list := f.Suggest(t.Context(), s, "b", "Blog", true); len(list) != 1 || list[0].New || list[0].Path != filepath.Join(home, "products", "blog") {
		t.Errorf("%+v", list)
	}
	// What is made is empty and goes away again
	undo, err := f.Make(control.Place{Path: filepath.Join(home, "more", "deep"), New: true})
	if err != nil {
		t.Fatal(err)
	}
	undo()
	if _, err := os.Stat(filepath.Join(home, "more")); err == nil {
		t.Error("the new folder is still there")
	}
	if _, err := f.Make(control.Place{Path: filepath.Join(home, ".ssh", "x"), New: true}); err == nil {
		t.Error("it made one where logins are")
	}
}
