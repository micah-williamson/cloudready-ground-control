package control_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

var (
	shop  = protocol.ForProduct{ID: fake.Product.ID, Name: fake.Product.Name, Others: protocol.Nobody}
	blog  = protocol.ForProduct{ID: "prod_blog", Name: "Blog", Others: protocol.Everyone, People: 4}
	notes = protocol.ForProduct{ID: "prod_notes", Name: "Team Notes", Others: protocol.Nobody}
)

// told is what CloudReady heard last about a product.
func (r *trial) told(id string) protocol.ToldProduct {
	var last protocol.ToldProduct
	hellos := r.server.Hellos()
	lists := [][]protocol.ToldProduct{hellos[len(hellos)-1].Products}
	for _, m := range r.server.Got() {
		if p, ok := m.(protocol.ProductsHere); ok {
			lists = append(lists, p.Products)
		}
	}
	for _, p := range lists[len(lists)-1] {
		if p.Product == id {
			last = p
		}
	}
	return last
}

func (r *trial) tells(want protocol.ToldProduct) {
	r.t.Helper()
	fake.Eventually(r.t, "CloudReady hears it", func() bool { return r.told(want.Product) == want })
}

func inProducts(name string) string { return filepath.Join("~", "products", name) }

func TestConnectToAProduct(t *testing.T) {
	for name, one := range map[string]struct {
		answer ask.Answer
		others protocol.Agreed
	}{"for everyone": {ask.Yes, protocol.Yes}, "only for me": {ask.Other, protocol.No}} {
		t.Run(name, func(t *testing.T) {
			r := set(t, nil)
			r.server.Connected(1)
			r.server.Has(shop, blog)
			q := r.asks(1)
			if want := (ask.Question{Title: "Connect this computer to Blog?", Yes: "Connect", Other: "Only for me", No: "Don’t connect",
				Text: "Agents of the product Blog can then run here.\n\n4 people can use it, and whoever joins the product later. Their agents use your logins for Claude Code and Git."}); q != want {
				t.Errorf("%+v", q)
			}
			r.tells(protocol.ToldProduct{Product: blog.ID, Others: protocol.StillAsked})
			if r.product(blog.ID).ID != "" {
				t.Error("it is in the settings without a yes")
			}
			r.person.Answers <- one.answer
			q = r.asks(2)
			if q.Title != "Where are the projects of Blog?" || !strings.Contains(q.Text, inProducts("blog")+"\nNew and empty. An agent can clone the repository into it.") {
				t.Errorf("%+v", q)
			}
			home, _ := os.UserHomeDir()
			if _, err := os.Stat(filepath.Join(home, "products")); err == nil {
				t.Error("the folder was made without a yes")
			}
			r.person.Answers <- ask.Yes
			r.tells(protocol.ToldProduct{Product: blog.ID, Folder: inProducts("blog"), Alone: true, Others: one.others})
			if p := r.product(blog.ID); p.Others != one.others || p.Refused != (one.others == protocol.No) {
				t.Errorf("%+v", p)
			}
			start := ofNora(1)
			start.Product = protocol.Product{ID: blog.ID, Name: blog.Name}
			r.server.Send(start)
			if one.others == protocol.Yes {
				r.states("start_1", "starting running")
			} else {
				r.states("start_1", "failed:not-shared")
			}
			// The one for the folder of all stays as it was, and nothing is asked again
			r.quit()
			r.run()
			r.server.Connected(2)
			fake.Never(t, "another question", func() bool { return len(r.person.Asked()) > 2 })
			if p := r.product(shop.ID); p.Folder != "" || p.Others != protocol.No {
				t.Errorf("%+v", p)
			}
		})
	}
}

func TestDontConnect(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.person.Answers <- ask.No
	r.server.Has(shop, blog)
	leave := protocol.Leave{Product: blog.ID}
	fake.Eventually(t, "it leaves", func() bool { return count(r, leave) == 1 })
	// It didn't arrive, so it is said again, and nobody is asked again
	r.server.Drop()
	r.server.Connected(2)
	fake.Eventually(t, "it leaves again", func() bool { return count(r, leave) == 2 })
	if n := len(r.person.Asked()); n != 1 || r.product(blog.ID).ID != "" {
		t.Errorf("asked %d times, %+v", n, r.product(blog.ID))
	}
	// Someone connects it anew later
	r.server.Has(shop)
	r.server.Has(shop, blog)
	r.asks(2)
	if count(r, leave) != 2 {
		t.Error("it left again without a question")
	}
}

func TestNoAnswerIsNoYes(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Has(shop, blog)
	r.asks(1)
	r.person.Answers <- ask.None
	open := func() []control.Joining { return r.Look().Open }
	fake.Eventually(t, "it is closed", func() bool { return r.person.Open() == 0 })
	r.server.Has(shop, blog, notes) // the other one is asked all the same
	if q := r.asks(2); q.Title != "Connect this computer to Team Notes?" || q.Other != "" || q.Text != "Agents of the product Team Notes can then run here." {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Yes
	r.asks(3)
	r.person.Answers <- ask.No // "Later", for the folder
	fake.Never(t, "a question by itself", func() bool { return len(r.person.Asked()) > 3 })
	if len(open()) != 2 || r.product(blog.ID).ID != "" || r.product(notes.ID).ID != "" {
		t.Errorf("%+v", open())
	}
	r.AskProducts()
	if q := r.asks(4); q.Title != "Connect this computer to Blog?" {
		t.Errorf("%+v", q)
	}
	// It is over in CloudReady
	r.server.Has(shop, notes)
	if q := r.asks(5); q.Title != "Connect this computer to Team Notes?" {
		t.Errorf("%+v", q)
	}
	// After a new start it is asked again
	r.quit()
	r.run()
	r.server.Connected(2)
	if q := r.asks(6); q.Title != "Connect this computer to Team Notes?" {
		t.Errorf("%+v", q)
	}
}

func TestTheSharingIsTurnedOnLater(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	shared := shop
	shared.Others, shared.People = protocol.Some, 1
	r.server.Has(shared)
	if want := (ask.Question{Title: "Let others use this computer for Shop?", Yes: "Let them use it", No: "Only for me",
		Text: "1 person can use it. Their agents use your logins for Claude Code and Git."}); r.asks(1) != want {
		t.Errorf("%+v", r.asks(1))
	}
	folder := filepath.Join("~", "shop")
	r.tells(protocol.ToldProduct{Product: shop.ID, Folder: folder, Others: protocol.StillAsked})
	r.server.Send(start(1)) // the runner goes on meanwhile
	r.states("start_1", "starting running")
	r.person.Answers <- ask.No
	r.tells(protocol.ToldProduct{Product: shop.ID, Folder: folder, Others: protocol.No})

	// It isn't asked again, but the person can say something else
	r.server.Drop()
	r.server.Connected(2)
	r.AskProducts()
	fake.Never(t, "the same question", func() bool { return len(r.person.Asked()) > 1 })
	if open := r.Look().Open; len(open) != 1 || !open[0].Refused {
		t.Errorf("%+v", open)
	}
	// After it was only for the runner, it is a new question
	r.server.Has(shop)
	r.server.Has(shared)
	r.asks(2)
	r.person.Answers <- ask.Yes
	if q := r.asks(3); !strings.Contains(q.Text, folder) || strings.Contains(q.Text, "New and empty") {
		t.Errorf("%+v", q) // it needs one of its own now, and nobody else is in this one
	}
	r.person.Answers <- ask.Yes
	r.tells(protocol.ToldProduct{Product: shop.ID, Folder: folder, Alone: true, Others: protocol.Yes})
	if len(r.Look().Agents) != 1 {
		t.Error("the agent of the runner stopped")
	}
}

func TestAYesIsOnlyForWhatWasAsked(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	alone := blog
	alone.Others, alone.People = protocol.Nobody, 0
	r.server.Has(shop, alone)
	r.asks(1)
	old := r.Look().Open[0]
	r.server.Has(shop, blog) // the question is taken back, and comes with what is new
	if q := r.asks(2); q.Other != "Only for me" || r.person.Open() != 1 {
		t.Errorf("%+v", q)
	}
	home, _ := os.UserHomeDir()
	folder := filepath.Join(home, "blog")
	os.Mkdir(folder, 0o700)
	if err := r.Connect(control.Agreed{About: old, Others: true, Folder: folder}); err == nil {
		t.Error("nobody read that others can use it")
	}
	if err := r.Connect(control.Agreed{About: old, Folder: folder}); err != nil { // in the terminal
		t.Error(err)
	}
	if err := r.Connect(control.Agreed{About: old, Folder: folder}); err == nil {
		t.Error("it counted twice")
	}
	// The question about others is still open, as one of its own
	if q := r.asks(3); q.Title != "Let others use this computer for Blog?" {
		t.Errorf("%+v", q)
	}
}

func TestCloudReadyDisconnectsAProduct(t *testing.T) {
	r := set(t, func(s *settings.Settings) {
		home, _ := os.UserHomeDir()
		folder := filepath.Join(home, "blog")
		os.Mkdir(folder, 0o700)
		folder, _ = filepath.EvalSymlinks(folder)
		s.Products = append(s.Products, settings.Product{ID: blog.ID, Name: blog.Name, Folder: folder, Others: protocol.Yes})
	})
	r.server.Connected(1)
	for n := range 2 {
		m := start(n + 1)
		m.Product = protocol.Product{ID: blog.ID, Name: blog.Name}
		if n == 1 {
			m.Chat, m.Name, m.By, m.Own = "other", "", fake.Nora, false
		}
		r.server.Send(m)
	}
	r.server.Send(start(3))
	r.runner.Agent(t, 3)
	r.server.Has(shop)
	r.states("start_1", "starting running stopped")
	r.states("start_2", "starting running stopped")
	if a := r.Look().Agents; len(a) != 1 || a[0].Product != "Shop" {
		t.Errorf("%+v", a)
	}
	home, _ := os.UserHomeDir()
	if _, err := os.Stat(filepath.Join(home, "blog")); err != nil || r.product(blog.ID).ID != "" {
		t.Errorf("%v, %+v", err, r.product(blog.ID))
	}
	r.server.Has(shop, blog)
	r.asks(1) // what was agreed to is forgotten
	if r.product(blog.ID).ID != "" {
		t.Error("it is back without a yes")
	}
	r.person.Answers <- ask.Yes
	if q := r.asks(2); !strings.HasSuffix(q.Text, "\n"+filepath.Join("~", "blog")) { // where it was before is suggested
		t.Errorf("%+v", q)
	}
}

func TestWithoutASandboxNobodyElseCanUseIt(t *testing.T) {
	j := control.Joining{Product: "prod_blog", Name: "Blog", Others: protocol.Everyone, People: 2}
	if q, others := j.Question(settings.Defaults(), true); others || q.Other != "" || !strings.Contains(q.Text, "no sandbox on this system") {
		t.Errorf("%+v", q)
	}
	off := settings.Defaults()
	off.Sandbox = protocol.SandboxOff
	if q, others := j.Question(off, false); !others || !strings.Contains(q.Text, "It is off now") {
		t.Errorf("%+v", q)
	}
}

func TestTheAgentLimitIsAskedFor(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.AgentLimit = 43 })
	r.server.Connected(1)
	r.server.Send(protocol.Show{What: protocol.AgentLimit})
	r.server.Send(protocol.Show{What: protocol.AgentLimit}) // pressed twice
	if q := r.asks(1); q.Yes != "Allow 48" || q.Other != "Allow 50" || q.No != "Keep 43" {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Other
	if hello := r.server.Connected(2); hello.AgentLimit != 50 {
		t.Errorf("%+v", hello)
	}
	if n := len(r.person.Asked()); n != 1 {
		t.Errorf("asked %d times", n)
	}
}
