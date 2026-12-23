package control_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/ask"
	"github.com/oknormal/cloudready-ground-control/internal/fake"
	"github.com/oknormal/cloudready-ground-control/internal/private"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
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

// again starts Ground Control anew, for the nth connection. The one before has to be there already, or nobody knows which of them is the nth.
func (r *trial) again(connection int) {
	r.t.Helper()
	r.quit()
	r.run()
	r.server.Connected(connection)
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

	// Where the agent says that it works is where the next one starts, also after Ground Control was started again.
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

func TestTheMenuChoosesAFolder(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	home := filepath.Dir(r.folder)
	dev := filepath.Join(home, "dev")
	os.Mkdir(dev, 0o700)
	want, err := filepath.EvalSymlinks(dev)
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	// choose lets the dialog of the system give each of these in turn, and waits until it was closed for the last one.
	choose := func(chosen ...string) {
		t.Helper()
		called, done := make(chan struct{}, 1), make(chan struct{})
		n := 0
		pick := func(_ context.Context, start string) (string, error) {
			from = append(from, start)
			if n == len(chosen) {
				t.Error("asked once more")
				return "", nil
			}
			n++
			if n == 1 {
				called <- struct{}{}
			}
			if n == len(chosen) {
				defer close(done)
			}
			return chosen[n-1], nil
		}
		// The one before may not be quite over, and then this one does nothing.
		for range 500 {
			r.ChooseFolder(pick)
			select {
			case <-called:
				<-done
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		t.Fatal("never asked")
	}
	folder := func() string {
		now, err := r.store.Load()
		if err != nil {
			t.Fatal(err)
		}
		return now.Folder
	}
	asked := func() int { return len(r.person.Asked()) }

	choose(r.folder)                                 // the one that it is
	choose(filepath.Join(os.Getenv("HOME"), "shop")) // the same one, by a way with a link or a short name in it
	choose("")                                       // closed. It only opens once the ones before are over, so nothing was asked about them
	if asked() != 0 || !slices.Equal(from, []string{r.folder, r.folder, r.folder}) {
		t.Error("asked", r.person.Asked(), from)
	}
	r.person.Answers <- ask.No
	choose(dev)
	fake.Eventually(t, "the question", func() bool { return asked() == 1 && r.person.Open() == 0 })
	if q := r.person.Asked()[0]; q.Title != "Change the folder?" || !strings.Contains(q.Text, "everything in "+filepath.Join("~", "dev")) {
		t.Errorf("%+v", q)
	}
	if folder() != r.folder {
		t.Error("changed after a no")
	}

	// One that can't be used is said, and another can be chosen.
	r.person.Answers <- ask.No
	choose(home)
	fake.Eventually(t, "it is said", func() bool { return asked() == 2 && r.person.Open() == 0 })
	if q := r.person.Asked()[1]; q.Title != "That folder can't be used" || !strings.Contains(q.Text, "logins and settings") || folder() != r.folder {
		t.Errorf("%+v, %s", q, folder())
	}
	r.person.Answers <- ask.Yes // choose another
	r.person.Answers <- ask.Yes // change
	choose(home, dev)
	fake.Eventually(t, "changed", func() bool { return folder() == want })
	if hello := r.server.Connected(2); hello.Folder != settings.Show(want) {
		t.Errorf("%q", hello.Folder)
	}
}
