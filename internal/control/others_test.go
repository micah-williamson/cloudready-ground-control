package control_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// sharing are settings with a folder for the product, and a yes to agents of others there.
func sharing(s *settings.Settings) {
	s.Products[0].Folder, s.Products[0].Others, s.CommonFolder = s.CommonFolder, protocol.Yes, ""
}

// ofNora is a start for an agent of someone else.
func ofNora(n int) protocol.Start {
	m := start(n)
	m.Chat, m.Name, m.By, m.Own = "other_"+m.Start, "", fake.Nora, false
	return m
}

func TestAnAgentOfSomeoneElse(t *testing.T) {
	r := set(t, sharing)
	hello := r.server.Connected(1)
	if p := hello.Products; len(p) != 1 || p[0] != (protocol.ToldProduct{Product: fake.Product.ID, Folder: filepath.Join("~", "shop"), Alone: true, Others: protocol.Yes}) {
		t.Errorf("%+v", p)
	}
	r.server.Send(ofNora(1))
	job := r.runner.Agent(t, 1).Job
	if job.By != "Nora Lindqvist" || job.Folder != r.folder || !job.Only || job.Sandbox != protocol.SandboxOn || job.Settings.BrowserLocalhost != protocol.Never {
		t.Errorf("%+v", job)
	}
	r.states("start_1", "starting running")
	r.server.Send(protocol.Name{Start: "start_1", Name: "Secret plan"}) // CloudReady never does that
	r.server.Send(start(2))
	r.runner.Agent(t, 2)
	agents := r.Look().Agents
	if len(agents) != 2 || agents[0].By != "Nora Lindqvist" || agents[0].Name != "" || agents[0].Chat != "" || agents[1].By != "" || agents[1].Name != "Why?" {
		t.Errorf("%+v", agents)
	}
	r.StopAgent("start_1")
	r.states("start_1", "starting running stopped")
	r.quit()
	r.nothingOf("other_start_1", "Secret plan")
	if log := r.log(); !strings.Contains(log, "Started Nora Lindqvist's agent about Shop, in "+filepath.Join("~", "shop")) {
		t.Errorf("the log: %s", log)
	}
}

// An agent of another product can work around the folder of this one, and put a link in its place. Nothing starts there then, also not for the runner.
func TestAFolderThatBecameALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need rights there")
	}
	r := set(t, func(s *settings.Settings) {
		s.Products = append(s.Products, settings.Product{ID: "prod_blog", Name: "Blog", Folder: "", Others: protocol.No})
		shop := filepath.Join(s.CommonFolder, "shop")
		os.MkdirAll(shop, 0o700)
		s.Products[0].Folder = shop
	})
	r.server.Connected(1)
	r.server.Send(start(1))
	if job := r.runner.Agent(t, 1).Job; job.Folder != filepath.Join(r.folder, "shop") {
		t.Errorf("in %s", job.Folder)
	}
	secret := filepath.Join(filepath.Dir(r.folder), ".ssh")
	os.MkdirAll(secret, 0o700)
	os.Rename(filepath.Join(r.folder, "shop"), filepath.Join(r.folder, "shop-2"))
	os.Symlink(secret, filepath.Join(r.folder, "shop"))
	r.server.Send(start(2))
	r.states("start_2", "failed:folder-gone")
	os.Remove(filepath.Join(r.folder, "shop"))
	os.Symlink(filepath.Join(r.folder, "shop-2"), filepath.Join(r.folder, "shop"))
	r.server.Send(start(3))
	r.states("start_3", "failed:folder-gone")
	if r.runner.Count() != 1 {
		t.Error("it started")
	}
}

// nothingOf looks for words in all files of Outpost.
func (r *trial) nothingOf(words ...string) {
	r.t.Helper()
	files, _ := filepath.Glob(filepath.Join(r.store.Folder, "*"))
	for _, file := range files {
		data, _ := os.ReadFile(file)
		for _, word := range words {
			if strings.Contains(string(data), word) {
				r.t.Errorf("%q is in %s: %s", word, filepath.Base(file), data)
			}
		}
	}
}

func TestWhenAgentsOfOthersDontStart(t *testing.T) {
	folder := func(name string) string {
		home, _ := os.UserHomeDir()
		path := filepath.Join(home, name)
		os.MkdirAll(path, 0o700)
		path, _ = filepath.EvalSymlinks(path)
		return path
	}
	beside := func(path string) func(*settings.Settings) {
		return func(s *settings.Settings) {
			sharing(s)
			s.Products = append(s.Products, settings.Product{ID: "prod_blog", Name: "Blog", Folder: folder(path), Others: protocol.No})
		}
	}
	for what, change := range map[string]func(*settings.Settings){
		"nobody said yes":              func(s *settings.Settings) { sharing(s); s.Products[0].Others = protocol.No },
		"it is in the folder of all":   func(s *settings.Settings) { s.Products[0].Others = protocol.Yes },
		"the sandbox is off":           func(s *settings.Settings) { sharing(s); s.Sandbox = protocol.SandboxOff },
		"it isn't connected":           func(s *settings.Settings) { sharing(s); s.Products[0].ID = "prod_other" },
		"someone else ran it before":   func(s *settings.Settings) { sharing(s); s.Runner = "person_kim" },
		"another product is there too": beside("shop"),
		"another product is in it":     beside("shop/blog"),
		"another product is around it": func(s *settings.Settings) { beside("shop")(s); s.Products[0].Folder = folder("shop/web") },
		"another one is there by a link": func(s *settings.Settings) {
			sharing(s)
			home, _ := os.UserHomeDir()
			os.Symlink(folder("shop"), filepath.Join(home, "blog"))
			s.Products = append(s.Products, settings.Product{ID: "prod_blog", Folder: filepath.Join(home, "blog"), Others: protocol.No})
		},
		"its folder became a link": func(s *settings.Settings) {
			sharing(s)
			moved := folder("shop") + "-2"
			os.Rename(folder("shop"), moved)
			os.Symlink(moved, s.Products[0].Folder)
		},
	} {
		t.Run(what, func(t *testing.T) {
			r := set(t, change)
			r.server.Connected(1)
			r.server.Send(ofNora(1))
			r.states("start_1", "failed:not-shared")
			if r.runner.Count() != 0 {
				t.Error("it started")
			}
		})
	}
}

func TestWhoseAgentItIsIsKnownHere(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	lie := start(1)
	lie.By, lie.Own = fake.Nora, true
	r.server.Send(lie)
	r.states("start_1", "failed:not-shared")
	lie = ofNora(2)
	lie.By = fake.Runs
	r.server.Send(lie)
	r.states("start_2", "failed:not-shared")
	r.server.Send(start(3))
	r.states("start_3", "starting running")

	r.server.RunBy(fake.Nora.ID) // someone got into CloudReady, or it is broken
	r.server.Drop()
	r.server.Connected(2)
	mine := start(4)
	mine.By, mine.Own = fake.Nora, true
	r.server.Send(mine)
	r.states("start_4", "failed:not-shared")
	if s, _ := r.store.Load(); s.Runner != fake.Runs.ID {
		t.Errorf("the runner is %s", s.Runner)
	}
	if !strings.Contains(r.log(), "someone else runs this computer now") {
		t.Errorf("the log: %s", r.log())
	}
}

func TestAgentsOfOthersStop(t *testing.T) {
	for what, change := range map[string]func(*settings.Settings){
		"the sandbox is off":     func(s *settings.Settings) { s.Sandbox = protocol.SandboxOff },
		"nobody else may use it": func(s *settings.Settings) { s.Products[0].Others = protocol.No },
		"another folder": func(s *settings.Settings) {
			s.Products[0].Folder = filepath.Join(filepath.Dir(s.Products[0].Folder), "blog")
			os.Mkdir(s.Products[0].Folder, 0o700)
		},
	} {
		t.Run(what, func(t *testing.T) {
			r := set(t, sharing)
			r.server.Connected(1)
			r.server.Send(ofNora(1))
			r.server.Send(start(2))
			r.states("start_1", "starting running")
			r.states("start_2", "starting running")
			r.change(change)
			r.Reload()
			fake.Eventually(t, "only the agent of the runner", func() bool { a := r.Look().Agents; return len(a) == 1 && a[0].Start == "start_2" })
			fake.Never(t, "the agent of the runner stopped", func() bool { return len(r.Look().Agents) != 1 })
		})
	}
}

func TestOthersWaitForTheRunnerToo(t *testing.T) {
	r := set(t, func(s *settings.Settings) { sharing(s); waiting(s) })
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	fake.Eventually(t, "the question", func() bool { return r.person.Open() == 1 })
	if q := r.person.Asked()[0]; q.Title != "Start an agent for Nora Lindqvist?" {
		t.Errorf("%+v", q)
	}
	r.change(func(s *settings.Settings) { s.Products[0].Others = protocol.No }) // without telling Outpost
	r.Decide("start_1", true)
	r.states("start_1", "waiting stopped")
	if r.runner.Count() != 0 {
		t.Error("it started")
	}
}

func TestAfterTheUpdate(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Runner, s.Products = "", []settings.Product{} })
	r.server.Connected(1)
	fake.Eventually(t, "the product", func() bool { s, _ := r.store.Load(); return len(s.Products) == 1 })
	s, _ := r.store.Load()
	if s.Runner != fake.Runs.ID || s.Products[0] != (settings.Product{ID: fake.Product.ID, Name: fake.Product.Name, Others: protocol.No}) {
		t.Errorf("%+v", s)
	}
	fake.Eventually(t, "it says so", func() bool {
		for _, m := range r.server.Got() {
			if p, ok := m.(protocol.ProductsHere); ok {
				return len(p.Products) == 1 && p.Products[0].Folder == filepath.Join("~", "shop") && !p.Products[0].Alone
			}
		}
		return false
	})
	r.server.Send(start(1))
	r.states("start_1", "starting running")
	r.server.Has(protocol.ForProduct{ID: fake.Product.ID, Name: "Lumen Shop", Others: protocol.Nobody}, protocol.ForProduct{ID: "prod_blog", Name: "Blog", Others: protocol.Everyone, People: 3})
	fake.Eventually(t, "the other name", func() bool { s, _ := r.store.Load(); return s.Products[0].Name == "Lumen Shop" })
	if s, _ := r.store.Load(); len(s.Products) != 1 {
		t.Errorf("a product came in without a question: %+v", s.Products)
	}
	other := start(2)
	other.Product = protocol.Product{ID: "prod_blog", Name: "Blog"}
	r.server.Send(other)
	r.states("start_2", "failed:no-folder")
}

func TestAnOlderCloudReadyHasOneFolder(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.quit()
	r.server.Speaks(protocol.Waking)
	r.change(func(s *settings.Settings) { s.Runner, s.Products = "", []settings.Product{} })
	r.run()
	hello := r.server.Connected(2)
	if hello.Protocol != protocol.Waking || hello.Folder != filepath.Join("~", "shop") {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(1))
	r.states("start_1", "starting running")
	r.change(sharingAlso)
	r.Reload()
	fake.Eventually(t, "connected", func() bool { return r.Look().Link.State == link.Connected })
	if hello := r.server.Connected(3); hello.Folder != filepath.Join("~", "shop") {
		t.Errorf("%+v", hello)
	}
}

// sharingAlso is what a CloudReady that was taken back to an older version finds.
func sharingAlso(s *settings.Settings) {
	s.Runner = fake.Runs.ID
	s.Products = []settings.Product{{ID: fake.Product.ID, Name: fake.Product.Name, Folder: s.CommonFolder, Others: protocol.Yes}}
	s.CommonFolder = ""
}

func TestAfterTheUpdateWhenNothingCanBeWritten(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.quit()
	r.change(func(s *settings.Settings) { s.Runner, s.Products = "", []settings.Product{} })
	lock := filepath.Join(r.store.Folder, "settings.lock")
	os.Remove(lock)
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	r.run()
	r.server.Connected(2)
	r.server.Send(start(1))
	r.states("start_1", "starting running")
	if folder := r.runner.Agent(t, 1).Job.Folder; folder != r.folder {
		t.Errorf("it works in %s", folder)
	}
	r.server.Send(ofNora(2))
	r.states("start_2", "failed:not-shared")
}
