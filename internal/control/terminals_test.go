package control_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
)

// finder has agents in terminals that are only made up. Those that are real are in the tests of the package terminals.
type finder struct {
	mu     sync.Mutex
	server string
	there  []terminals.Terminal
	trouble,
	refuses error // why one doesn't end
	ends    []string
	blocked []protocol.BlockedTerminal
	unread  error // why it isn't known which ones are blocked
	reads   int
	hold    chan struct{} // ending one waits for it, when it is there
}

func (f *finder) Look(context.Context) ([]terminals.Terminal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.there), f.trouble
}

func (f *finder) Blocked(context.Context) ([]protocol.BlockedTerminal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return slices.Clone(f.blocked), f.unread
}

func (f *finder) block(err error, all ...protocol.BlockedTerminal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocked, f.unread = all, err
}

func (f *finder) End(_ context.Context, t terminals.Terminal) (protocol.How, error) {
	f.mu.Lock()
	f.ends = append(f.ends, t.Hash)
	hold, before := f.hold, len(f.there)
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuses != nil {
		return protocol.NotClosed, f.refuses
	}
	f.there = slices.DeleteFunc(f.there, func(one terminals.Terminal) bool { return one.Hash == t.Hash })
	if len(f.there) == before {
		return protocol.Gone, nil
	}
	return protocol.Closed, nil
}

func (f *finder) are(all ...terminals.Terminal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.there = all
}

func (f *finder) ended() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.ends, " ")
}

var hashA, hashB = strings.Repeat("a", 64), strings.Repeat("b", 64)

func within(t *testing.T, folders ...string) string {
	t.Helper()
	path := filepath.Join(folders...)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// setTerminals has one agent in a terminal in the folder, and one elsewhere.
func setTerminals(t *testing.T, change func(*settings.Settings)) (*trial, *finder, string) {
	f := &finder{}
	r := &trial{terminals: func(server string) control.Terminals { f.server = server; return f }}
	project := ""
	r.set(t, func(s *settings.Settings) {
		project = within(t, s.CommonFolder, "queue")
		f.are(terminals.Terminal{Hash: hashA, Folder: project}, terminals.Terminal{Hash: hashB, Folder: within(t, filepath.Dir(s.CommonFolder), "elsewhere")})
		if change != nil {
			change(s)
		}
	})
	return r, f, project
}

func taking(n int, hash string) protocol.Start {
	s := start(n)
	s.Takes = hash
	return s
}

// named is what CloudReady heard about agents in terminals after the hello, such as "[aa bb] []".
func (r *trial) named() string {
	var all []string
	for _, m := range r.server.Got() {
		if m, ok := m.(protocol.Terminals); ok {
			var short []string
			for _, one := range m.Terminals {
				short = append(short, one[:2])
			}
			all = append(all, "["+strings.Join(short, " ")+"]")
		}
	}
	return strings.Join(all, " ")
}

// ended is what it heard about their end, such as "start_1:ended".
func (r *trial) ended() string {
	var all []string
	for _, m := range r.server.Got() {
		if m, ok := m.(protocol.Ended); ok {
			all = append(all, m.Start+":"+string(m.How))
		}
	}
	return strings.Join(all, " ")
}

func (r *trial) says(what func() string, want string) {
	r.t.Helper()
	fake.Eventually(r.t, want+", not "+what(), func() bool { return what() == want })
}

func TestTakesOverFromATerminal(t *testing.T) {
	r, f, project := setTerminals(t, nil)
	if hello := r.server.Connected(1); !slices.Equal(hello.Terminals, []string{hashA, hashB}) || f.server != r.server.URL {
		t.Fatalf("%q, for %s", hello.Terminals, f.server)
	}
	r.server.Send(taking(1, hashA))
	if job := r.runner.Agent(t, 1).Job; job.Project != project || job.Folder != r.folder {
		t.Errorf("it starts in %s", job.Project)
	}
	r.states("start_1", "starting running")
	if f.ended() != "" {
		t.Fatal("the old one ended before anybody said so")
	}
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:ended")
	r.says(r.named, "[bb]")
	if f.ended() != hashA {
		t.Errorf("ended: %s", f.ended())
	}
	// The answer can get lost, so it is asked again. That ends nothing more, also after the new agent is gone, and after another start of Outpost.
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:ended start_1:ended")
	r.server.Send(protocol.Stop{Start: "start_1"})
	r.states("start_1", "starting running stopped")
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:ended start_1:ended start_1:ended")
	r.quit()
	r.run()
	r.server.Connected(2)
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:ended start_1:ended start_1:ended start_1:ended")
	if f.ended() != hashA {
		t.Errorf("ended: %s", f.ended())
	}
	if log := r.log(); !strings.Contains(log, "The agent in the terminal ended") || strings.Contains(log, hashA) {
		t.Error(log)
	}
}

func TestWhatCannotBeEnded(t *testing.T) {
	r, f, _ := setTerminals(t, func(s *settings.Settings) { s.Permissions.NewChat = protocol.Ask })
	r.server.Connected(1)
	for i, takes := range []string{strings.Repeat("c", 64), strings.Repeat("d", 64)} { // ones that aren't there
		r.server.Send(taking(i+1, takes))
		r.states(start(i+1).Start, "failed:other")
		r.server.Send(protocol.End{Start: start(i + 1).Start})
	}
	r.says(r.ended, "start_1:failed start_2:failed")
	r.server.Send(protocol.End{Start: "start_nobody"})
	r.says(r.ended, "start_1:failed start_2:failed start_nobody:failed")
	// One that waits to be approved, and one that took over from nobody.
	r.server.Send(taking(3, hashA))
	r.states("start_3", "waiting")
	r.server.Send(protocol.End{Start: "start_3"})
	r.says(r.ended, "start_1:failed start_2:failed start_nobody:failed start_3:failed")
	r.Decide("start_3", false)
	r.states("start_3", "waiting declined")
	r.server.Send(start(4))
	r.states("start_4", "waiting")
	r.Decide("start_4", true)
	r.states("start_4", "waiting starting running")
	r.server.Send(protocol.End{Start: "start_4"})
	r.says(r.ended, "start_1:failed start_2:failed start_nobody:failed start_3:failed start_4:failed")
	if f.ended() != "" || r.runner.Count() != 1 {
		t.Errorf("ended %q, %d agents", f.ended(), r.runner.Count())
	}
}

func TestOneThatStays(t *testing.T) {
	r, f, _ := setTerminals(t, nil)
	f.refuses, f.hold = errors.New("it is still there"), make(chan struct{})
	r.server.Connected(1)
	r.server.Send(taking(1, hashA))
	r.states("start_1", "starting running")
	// Twice at the same time is once.
	r.server.Send(protocol.End{Start: "start_1"})
	r.server.Send(protocol.End{Start: "start_1"})
	fake.Eventually(t, "it is asked to end", func() bool { return f.ended() == hashA })
	fake.Never(t, "once more", func() bool { return f.ended() != hashA })
	close(f.hold)
	r.says(r.ended, "start_1:failed")
	f.mu.Lock()
	f.refuses = nil
	f.mu.Unlock()
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:failed start_1:ended")
	r.says(r.named, "[bb]")
}

func TestAskedBeforeItTakesOver(t *testing.T) {
	r, f, project := setTerminals(t, waiting)
	r.server.Connected(1)
	r.server.Send(taking(1, hashA))
	fake.Eventually(t, "the question", func() bool { return r.person.Open() == 1 })
	q := r.person.Asked()[0]
	if q.Title != "Take over the agent in a terminal?" || !strings.Contains(q.Text, "Shop, in "+filepath.Join("~", "shop", "queue")) || q.Yes != "Take over" {
		t.Errorf("%+v", q)
	}
	if s := r.Look(); len(s.Agents) != 1 || !s.Agents[0].Takes {
		t.Errorf("%+v", s.Agents)
	}
	// The old one can be closed meanwhile. The new one starts all the same, where that one was.
	f.are()
	r.says(r.named, "[]")
	r.person.Answers <- ask.Yes
	if job := r.runner.Agent(t, 1).Job; job.Project != project {
		t.Errorf("it starts in %s", job.Project)
	}
	r.states("start_1", "waiting starting running")
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:gone")

}

// The folder of the agents can be another one when the person says yes. What counts is the one of then.
func TestAnotherFolderWhileItWaits(t *testing.T) {
	r, f, _ := setTerminals(t, waiting)
	r.server.Connected(1)
	outside := filepath.Join(filepath.Dir(r.folder), "elsewhere")
	for i, one := range []struct {
		takes, folder, startsIn string
	}{
		{hashA, within(t, filepath.Dir(r.folder), "other"), within(t, filepath.Dir(r.folder), "other")}, // the old one was inside, and isn't any more
		{hashB, within(t, outside), within(t, outside)},                                                 // and the other way round
	} {
		n := start(i + 1).Start
		r.server.Send(taking(i+1, one.takes))
		r.states(n, "waiting")
		r.change(func(s *settings.Settings) { s.CommonFolder = one.folder })
		r.Decide(n, true)
		if job := r.runner.Agent(t, i+1).Job; job.Folder != one.folder || job.Project != one.startsIn {
			t.Errorf("%d: it starts in %s, with %s", i+1, job.Project, job.Folder)
		}
		r.states(n, "waiting starting running")
		r.server.Send(protocol.Stop{Start: n})
		r.states(n, "waiting starting running stopped")
	}
	if f.ended() != "" {
		t.Errorf("ended: %s", f.ended())
	}
}

func TestTakesOverFromOutsideOfTheFolder(t *testing.T) {
	r, f, _ := setTerminals(t, waiting)
	r.server.Connected(1)
	r.server.Send(taking(1, hashB))
	fake.Eventually(t, "the question", func() bool { return r.person.Open() == 1 })
	if q := r.person.Asked()[0]; !strings.Contains(q.Text, "Shop, in "+filepath.Join("~", "shop")+"\n") {
		t.Errorf("%+v", q)
	}
	r.person.Answers <- ask.Yes
	if job := r.runner.Agent(t, 1).Job; job.Project != r.folder || job.Folder != r.folder {
		t.Errorf("it starts in %s, with %s", job.Project, job.Folder)
	}
	r.states("start_1", "waiting starting running")
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:ended")
	r.says(r.named, "[aa]")
	if f.ended() != hashB {
		t.Errorf("ended: %s", f.ended())
	}
	log := r.log()
	for _, want := range []string{
		"Starting the agent for chat chat_1 about Shop, in " + filepath.Join("~", "shop"),
		"Ending the agent in a terminal in " + filepath.Join("~", "elsewhere"),
	} {
		if !strings.Contains(log, want) {
			t.Errorf("%q isn't in the log:\n%s", want, log)
		}
	}
}

// Also one whose folder only seems to be in the folder, or can't be resolved, gets nothing outside of it.
func TestWhereItStartsForAFolderThatLeadsOut(t *testing.T) {
	r, f, _ := setTerminals(t, nil)
	r.server.Connected(1)
	folders := []string{filepath.Join(r.folder, "gone"), ""}
	if runtime.GOOS != "windows" {
		link := filepath.Join(r.folder, "link")
		if err := os.Symlink(filepath.Dir(r.folder), link); err != nil {
			t.Fatal(err)
		}
		folders = append(folders, link)
	}
	for i, folder := range folders {
		hash := strings.Repeat(string(rune('c'+i)), 64)
		f.are(terminals.Terminal{Hash: hash, Folder: folder})
		r.says(func() string { all := strings.Fields(r.named()); return strings.Join(all[max(0, len(all)-1):], "") }, "["+hash[:2]+"]")
		n := start(i + 1).Start
		r.server.Send(taking(i+1, hash))
		if job := r.runner.Agent(t, i+1).Job; job.Project != r.folder || job.Folder != r.folder {
			t.Errorf("%q: it starts in %s, with %s", folder, job.Project, job.Folder)
		}
		r.states(n, "starting running")
		r.server.Send(protocol.Stop{Start: n})
		r.states(n, "starting running stopped")
	}
}

func TestNoFolderOffersNone(t *testing.T) {
	r, _, _ := setTerminals(t, func(s *settings.Settings) { s.CommonFolder = "" })
	if hello := r.server.Connected(1); len(hello.Terminals) != 0 {
		t.Errorf("%q", hello.Terminals)
	}
	r.server.Send(taking(1, hashA))
	r.states("start_1", "failed:no-folder")
	if r.named() != "" {
		t.Errorf("it offers some: %s", r.named())
	}
}

func TestSaysWhoIsInTerminals(t *testing.T) {
	r, f, project := setTerminals(t, nil)
	r.server.Connected(1)
	shop := within(t, r.folder)
	f.are(terminals.Terminal{Hash: hashA, Folder: project}, terminals.Terminal{Hash: hashB, Folder: shop})
	fake.Never(t, "the same once more", func() bool { return r.named() != "" })
	f.are(terminals.Terminal{Hash: hashB, Folder: filepath.Join(shop, "gone")}) // wherever one works, it is offered
	r.says(r.named, "[bb]")
	f.are()
	r.says(r.named, "[bb] []")
	f.are(terminals.Terminal{Hash: hashA, Folder: project})
	r.says(r.named, "[bb] [] [aa]")
	// With another folder and other permissions, the hello names them all the same.
	r.change(func(s *settings.Settings) {
		s.CommonFolder, s.Permissions.Deploy = within(t, filepath.Dir(shop), "other"), protocol.Never
	})
	r.Reload()
	if hello := r.server.Connected(2); !slices.Equal(hello.Terminals, []string{hashA}) {
		t.Errorf("%q", hello.Terminals)
	}
	f.mu.Lock()
	f.trouble = errors.New("no more")
	f.mu.Unlock()
	fake.Eventually(t, "the trouble in the log", func() bool { return strings.Count(r.log(), "Agents in terminals can't be found: no more") == 1 })
	fake.Never(t, "the same in the log again", func() bool { return strings.Count(r.log(), "can't be found") != 1 })
}

// Without what finds them, as in all other tests, there is nobody.
func TestNoTerminals(t *testing.T) {
	r := set(t, nil)
	if hello := r.server.Connected(1); len(hello.Terminals) != 0 {
		t.Errorf("%q", hello.Terminals)
	}
	r.server.Send(taking(1, hashA))
	r.states("start_1", "failed:other")
}

// migrates is what CloudReady was asked to migrate, such as "aa bb".
func (r *trial) migrates() string {
	var all []string
	for _, m := range r.server.Got() {
		if m, ok := m.(protocol.Migrate); ok {
			all = append(all, m.Terminal[:2])
		}
	}
	return strings.Join(all, " ")
}

func TestMigrate(t *testing.T) {
	r, f, project := setTerminals(t, nil)
	r.server.Connected(1)
	fake.Eventually(t, "both are there", func() bool { return len(r.Look().Terminals) == 2 })
	want := control.Terminal{Hash: hashA, Folder: settings.Show(project)}
	if got := r.Look().Terminals; got[0] != want || got[1].Hash != hashB {
		t.Errorf("%+v", got)
	}
	if r.Migrate(strings.Repeat("c", 64)) || r.Migrate("") {
		t.Error("one that isn't there can be migrated")
	}
	if !r.Migrate(hashA) {
		t.Error("it can't be migrated")
	}
	r.says(r.migrates, "aa")
	if want.Asked = true; r.Look().Terminals[0] != want {
		t.Errorf("%+v", r.Look().Terminals)
	}
	// Once an agent takes over from it, there is nothing more to press
	r.server.Send(taking(1, hashA))
	r.states("start_1", "starting running")
	if got := r.Look().Terminals; len(got) != 1 || got[0].Hash != hashB || r.Migrate(hashA) {
		t.Errorf("%+v", got)
	}
	// When that failed, it can be pressed again
	r.runner.Agent(t, 1).End(errors.New("no"))
	fake.Eventually(t, "it is back", func() bool { return len(r.Look().Terminals) == 2 })
	if r.Look().Terminals[0].Asked {
		t.Error("it is still said to move")
	}
	f.are()
	fake.Eventually(t, "nobody is there", func() bool { return len(r.Look().Terminals) == 0 })
	if r.Migrate(hashB) || r.migrates() != "aa" {
		t.Errorf("asked for %s", r.migrates())
	}
}

func TestNothingToMigrateWithAnOlderCloudReady(t *testing.T) {
	r, _, _ := setTerminals(t, nil)
	r.server.Connected(1)
	r.quit()
	r.server.Speaks(4)
	r.run()
	r.server.Connected(2)
	fake.Never(t, "it is offered", func() bool { return len(r.Look().Terminals) > 0 || r.Migrate(hashA) })
}
