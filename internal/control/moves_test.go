package control_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/moves"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

var garden = settings.Product{ID: "prod_garden", Name: "Garden", Others: protocol.No}

// shares is an Outpost where two products share a folder, with a repository each, and with a new folder for the first one.
func shares(t *testing.T) (r *trial, fresh string) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("there is no git")
	}
	r = set(t, func(s *settings.Settings) { s.Products = append(s.Products, garden) })
	r.server.Connected(1)
	for _, path := range []string{"web", "garden", "notes"} {
		git(t, r.dirs(path)[0], "init", "-q")
	}
	git(t, r.at("web"), "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first")
	git(t, r.at("web"), "worktree", "add", "-q", r.at("web-next"))
	fresh = filepath.Join(filepath.Dir(r.folder), "products")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	// Agents of both worked there
	for i, one := range []struct{ product, at string }{{fake.Product.ID, "web-next"}, {garden.ID, "garden"}} {
		m := start(90 + i)
		m.Product.ID = one.product
		r.server.Send(m)
		a := r.runner.Agent(t, i+1)
		if err := a.Host.Project(r.at(one.at)); err != nil {
			t.Fatal(err)
		}
		r.stops(90 + i)
	}
	return r, fresh
}

func git(t *testing.T, dir string, arguments ...string) string {
	t.Helper()
	cmd := exec.Command("git", arguments...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", arguments, out)
	}
	return string(out)
}

func (r *trial) at(name string) string { return filepath.Join(r.folder, name) }

// is fails unless the project of the first product is in one folder, and the settings say so.
func (r *trial) isIn(folder, own string) {
	r.t.Helper()
	for _, name := range []string{"web", "web-next"} {
		git(r.t, filepath.Join(folder, name), "status")
	}
	s, err := r.store.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	if p := s.Product(fake.Product.ID); p.Folder != own || s.CommonFolder != r.folder || r.Look().Moving {
		r.t.Errorf("%+v", s)
	}
}

func (r *trial) plan(folder string) control.Moving {
	r.t.Helper()
	m, err := r.PlanMove(r.t.Context(), fake.Product.ID, folder)
	if err != nil {
		r.t.Fatal(err)
	}
	return m
}

func TestMoveProjects(t *testing.T) {
	r, fresh := shares(t)
	m := r.plan(fresh)
	var said []string
	for _, p := range m.Projects {
		said = append(said, p.ID+": "+p.About())
	}
	if want := []string{"web: with 1 worktree", "garden: Seems to belong to Garden", "notes: Not sure whose this is"}; !slices.Equal(said, want) || !m.Projects[0].Chosen || m.Projects[1].Chosen {
		t.Errorf("%q", said)
	}

	// While agents are in the way, nothing moves: one that works there, one of the product, and one that could open the new place
	for i, one := range []struct{ product, project, why string }{{garden.ID, "web", "An agent works in web now."}, {fake.Product.ID, "notes", "works for"}} {
		s := start(i + 1)
		s.Product.ID = one.product
		r.server.Send(s)
		a := r.runner.Agent(t, 3+i)
		if err := a.Host.Project(r.at(one.project)); err != nil {
			t.Fatal(err)
		}
		err := r.Move(t.Context(), m.ID, []string{"web"})
		if !strings.Contains(strings.Join(moves.Reasons(err), " "), one.why) {
			t.Error(err)
		}
		r.stops(i + 1)
	}
	r.isIn(r.folder, "")
	for _, wrong := range []string{"", "move_other"} {
		if r.Move(t.Context(), wrong, []string{"web"}) == nil {
			t.Error("moved what nobody saw")
		}
	}

	if err := r.Move(t.Context(), m.ID, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	r.isIn(fresh, fresh)
	done := r.Look().Moves
	if len(done) != 1 || !slices.Equal(done[0].Projects, []string{"web"}) || done[0].Name != fake.Product.Name {
		t.Fatalf("%+v", done)
	}
	// Its agents go on in the project that they had
	r.server.Send(start(5))
	if a := r.runner.Agent(t, 5); a.Job.Folder != fresh || a.Job.Project != filepath.Join(fresh, "web-next") {
		t.Errorf("%+v", a.Job)
	}
	r.stops(5)

	// An agent of another product could open what comes back, without protection
	other := start(6)
	other.Product.ID = garden.ID
	r.server.Send(other)
	r.runner.Agent(t, 6)
	if err := r.UndoMove(t.Context(), done[0].ID); !strings.Contains(strings.Join(moves.Reasons(err), " "), "can open") {
		t.Error(err)
	}
	r.stops(6)
	r.isIn(fresh, fresh)

	// It lasts over a restart
	r.again(2)
	if err := r.UndoMove(t.Context(), done[0].ID); err != nil {
		t.Fatal(err)
	}
	r.isIn(r.folder, "")
	if left := r.Look(); len(left.Moves) > 0 || left.HalfMoved != "" {
		t.Errorf("%+v", left)
	}
	if entries, _ := os.ReadDir(fresh); len(entries) > 0 {
		t.Error(entries)
	}
}

// The folder of before belongs to another product by now, so nothing can come back into it.
func TestUndoIntoTheFolderOfAnother(t *testing.T) {
	r, fresh := shares(t)
	if err := r.Move(t.Context(), r.plan(fresh).ID, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Change("test", func(s *settings.Settings) error { s.Give(garden.ID, garden.Name, r.folder); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.UndoMove(t.Context(), r.Look().Moves[0].ID); err == nil || !strings.Contains(err.Error(), "belongs to Garden now") {
		t.Error(err)
	}
	git(t, filepath.Join(fresh, "web"), "status")
}

func TestAgentsWaitWhileProjectsMove(t *testing.T) {
	r, fresh := shares(t)
	m := r.plan(fresh)
	unlock, err := private.Lock(filepath.Join(r.store.Folder, "settings.lock")) // the last step waits for it
	if err != nil {
		t.Fatal(err)
	}
	over := make(chan error, 1)
	go func() { over <- r.Move(context.Background(), m.ID, []string{"web"}) }()
	fake.Eventually(t, "it moves", func() bool { return r.Look().Moving })
	r.server.Send(start(1))
	r.states("start_1", "starting")
	if r.Move(t.Context(), m.ID, []string{"web"}) == nil {
		t.Error("two at once")
	}
	fake.Never(t, "an agent", func() bool { return r.runner.Count() > 2 })
	unlock()
	if err := <-over; err != nil {
		t.Fatal(err)
	}
	if a := r.runner.Agent(t, 3); a.Job.Folder != fresh || a.Job.Project != filepath.Join(fresh, "web-next") {
		t.Errorf("%+v", a.Job)
	}
}

func TestAMoveThatWasStopped(t *testing.T) {
	r, fresh := shares(t)
	r.quit()
	stopped := func(settle func(moves.Record) error) {
		t.Helper()
		plan, err := moves.Look(t.Context(), r.folder, fresh, moves.Product{ID: fake.Product.ID, Name: fake.Product.Name}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { recover() }() // as if the program had ended there
		moves.Journal{File: r.store.Moves(), Settle: settle}.Move(t.Context(), plan, []string{"web"}, "")
		t.Error("it wasn't stopped")
	}
	// All of it was moved, and only the settings didn't know
	stopped(func(moves.Record) error { panic("stopped") })
	r.run()
	r.isIn(fresh, fresh)
	if err := r.UndoMove(t.Context(), r.Look().Moves[0].ID); err != nil {
		t.Fatal(err)
	}
	r.isIn(r.folder, "")
	r.quit()

	// It can't go on, because the settings can't be changed so, and not go back. No agent starts there, until it can
	stopped(func(moves.Record) error { panic("stopped") })
	r.change(func(s *settings.Settings) { s.Product(garden.ID).Folder = fresh })
	if err := os.WriteFile(r.at("web"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.run()
	r.server.Connected(3)
	if r.Look().HalfMoved == "" {
		t.Fatal("nobody hears of it")
	}
	r.server.Send(start(1))
	r.states("start_1", "failed:other")
	if r.FinishMove(t.Context()) == nil {
		t.Error("finished")
	}
	r.AskUndoMove("")
	fake.Eventually(t, "it says why", func() bool { return r.person.Open() == 1 })
	if all := r.person.Asked(); all[len(all)-1].Title != "Projects are only partly moved" || all[len(all)-1].Yes != "Try again" {
		t.Errorf("%+v", all[len(all)-1])
	}
	os.Remove(r.at("web"))
	r.person.Answers <- ask.Yes
	fake.Eventually(t, "it is settled", func() bool { now := r.Look(); return now.HalfMoved == "" && !now.Moving })
	r.isIn(r.folder, "")
	r.server.Send(start(2))
	if a := r.runner.Agent(t, 3); a.Job.Folder != r.folder {
		t.Errorf("%+v", a.Job)
	}
}

func TestMoveFromTheMenu(t *testing.T) {
	r, _ := shares(t)
	r.together = repositories.Together
	r.again(2)
	// answered chooses the folder that is suggested, and gives the last question once all of the answers were given
	answered := func(do func(), answers ...ask.Answer) ask.Question {
		t.Helper()
		before := len(r.person.Asked())
		fake.Eventually(t, "it asks", func() bool { do(); return len(r.person.Asked()) > before })
		for i, one := range answers {
			fake.Eventually(t, "the next question", func() bool { return len(r.person.Asked()) == before+i+1 })
			r.person.Answers <- one
		}
		fake.Eventually(t, "no question is open", func() bool { return r.person.Open() == 0 && !r.Look().Moving })
		all := r.person.Asked()
		return all[len(all)-1]
	}
	folder := func() { r.ChooseFolder(fake.Product.ID) }

	q := answered(folder, ask.Yes, ask.None)
	if q.Title != "Move the projects of "+fake.Product.Name+"?" || q.Yes != "Move" || q.No != "Start empty" || len(q.Items.List) != 3 ||
		q.Items.List[0] != (ask.Item{Name: "web", About: "with 1 worktree", Chosen: true}) || q.Items.List[1].Chosen || !strings.Contains(q.Text, "These would move: web with 1 worktree.") {
		t.Errorf("%+v %+v", q, q.Items)
	}
	r.isIn(r.folder, "")
	home, _ := filepath.EvalSymlinks(os.Getenv("HOME"))
	fresh := filepath.Join(home, "products", "shop")
	fake.Eventually(t, "the new folder is gone again", func() bool { _, err := os.Stat(fresh); return err != nil })

	// Something is in the way, and then it isn't
	r.server.Send(start(1))
	a := r.runner.Agent(t, 3)
	if err := a.Host.Project(r.at("web")); err != nil {
		t.Fatal(err)
	}
	if q := answered(folder, ask.Yes, ask.Yes, ask.Yes, ask.No); q.Title != "Nothing was moved" || !strings.HasPrefix(q.Text, "An agent works in web now.") {
		t.Errorf("%+v", q)
	}
	r.isIn(r.folder, "")
	r.stops(1)
	answered(folder, ask.Yes, ask.Yes)
	fake.Eventually(t, "they moved", func() bool { return len(r.Look().Moves) == 1 })
	r.isIn(fresh, fresh)

	undo := func() { r.AskUndoMove(r.Look().Moves[0].ID) }
	answered(undo, ask.No)
	r.isIn(fresh, fresh)
	answered(undo, ask.Yes)
	fake.Eventually(t, "they are back", func() bool { return len(r.Look().Moves) == 0 })
	r.isIn(r.folder, "")
}
