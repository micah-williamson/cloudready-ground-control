package link_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// side is an end that only writes down what happens.
type side struct {
	mu       sync.Mutex
	received []protocol.FromServer
	arrived  int
	status   link.Status
	log      []string
	out      *link.Outbox
	slow     time.Duration // how long it takes to look at a message
}

func (s *side) Hello(version int) protocol.Hello {
	s.out.Restart()
	return protocol.Hello{Protocol: version, Version: "0.2.0", Name: "desk", System: "linux", Folder: "~/dev", Sandbox: "on", Products: []protocol.ToldProduct{},
		OthersMay: protocol.OthersMay{PushMain: "runner", Deploy: "runner"}, AgentLimit: 6,
		Permissions: protocol.Permissions{NewChat: "allow", Edit: "allow", Commands: "allow", Internet: "allow", Commit: "allow",
			PullRequest: "allow", PushMain: "never", Deploy: "never"},
		Agents: []protocol.AgentState{}}
}
func (s *side) Opened(protocol.Hello, protocol.Connected) {}
func (s *side) Received(m protocol.FromServer) {
	if _, ok := m.(protocol.Products); ok { // comes at the start of each connection
		return
	}
	time.Sleep(s.slow)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received = append(s.received, m)
}
func (s *side) Arrived(protocol.FromComputer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.arrived++
}
func (s *side) Changed(now link.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = now
}
func (s *side) Log(format string, _ ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, format)
}
func (s *side) got() []protocol.FromServer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.received)
}

const credential = "gc_0123456789012345678901234567890123456789012"

type trial struct {
	*side
	server *fake.Server
	link   *link.Link
	over   chan error
	stop   context.CancelFunc
}

func begin(t *testing.T, times link.Times, prepare func(*fake.Server)) trial {
	server := fake.NewServer(t)
	server.Know(credential)
	if prepare != nil {
		prepare(server)
	}
	s := &side{out: link.NewOutbox()}
	l := link.New(link.NewClient(server.URL, credential, "0.1.0"), s, s.out, times)
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan error, 1)
	go func() { over <- l.Run(ctx) }()
	t.Cleanup(stop)
	return trial{s, server, l, over, stop}
}

func (r trial) ends(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.over:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("it goes on")
		return nil
	}
}

func TestOnlyWholeAndKnownMessagesCount(t *testing.T) {
	r := begin(t, fake.Quick, nil)
	r.server.Connected(1)
	name := func(text string) string { return `{"type":"name","start":"start_1","name":"` + text + `"}` }
	for _, text := range []string{
		"data: {\"type\":\"run\",\"command\":\"ls\"}\n\n",
		"data: {\"type\":\"stop\",\"start\":\"start_1\",\"path\":\"/\"}\n\n",
		"data: {\"type\":\"connected\",\"connection\":\"connection_9\",\"name\":\"desk\",\"runner\":\"person_1\"}\n\n",
		"data: hello\n\n",
		"data: " + name(strings.Repeat("a", 70_000)) + "\n\n",
		": a comment\n\nevent: name\nid: 4\nretry: 1\n\n",
		"data: " + name("one") + "\n\n",
		"data: " + name("two") + "\r\n\r\n",
	} {
		r.server.Raw(text)
	}
	r.server.Mute(true) // a sign of life would end the line
	r.server.Raw("data: " + name("half"))
	fake.Eventually(t, "two messages", func() bool { return len(r.got()) == 2 })
	r.server.Drop() // in the middle of "half"
	r.server.Mute(false)
	r.server.Connected(2)
	r.server.Send(protocol.Name{Start: "start_1", Name: "three"})
	fake.Eventually(t, "the third", func() bool { return len(r.got()) == 3 })
	for i, want := range []string{"one", "two", "three"} {
		if got := r.got()[i].(protocol.Name).Name; got != want {
			t.Errorf("%q instead of %q", got, want)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	refused := 0
	for _, line := range r.log {
		if strings.HasPrefix(line, "Refused") {
			refused++
		}
	}
	if refused != 5 {
		t.Errorf("%d lines about something refused: %q", refused, r.log)
	}
}

func TestSignsOfLife(t *testing.T) {
	r := begin(t, fake.Quick, nil)
	r.server.Connected(1)
	fake.Eventually(t, "signs of life", func() bool { return r.server.Alive() >= 3 })
	r.server.Mute(true)
	r.server.Connected(2) // the first one was dead without saying so
}

func TestASlowComputerIsNoDeadConnection(t *testing.T) {
	r := begin(t, fake.Quick, nil)
	r.server.Connected(1)
	r.slow = 2 * fake.Quick.Quiet // such as with a slow disk
	for _, name := range []string{"one", "two"} {
		r.server.Send(protocol.Name{Start: "start_1", Name: name})
	}
	fake.Eventually(t, "two messages", func() bool { return len(r.got()) == 2 })
	if n := len(r.server.Hellos()); n != 1 {
		t.Errorf("%d connections", n)
	}
}

func TestSendsAgainUntilItArrives(t *testing.T) {
	var tries atomic.Int32
	r := begin(t, fake.Quick, nil)
	r.server.Connected(1)
	r.server.Refuse(func(q *http.Request) int {
		if tries.Add(1) <= 3 {
			return http.StatusBadGateway
		}
		return 0
	})
	r.out.Put(protocol.Agent{Start: "start_1", State: protocol.Running})
	r.out.Put(protocol.Agent{Start: "start_1", State: protocol.Stopped})
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	r.out.Empty(ctx)
	if got := r.server.States("start_1"); got != "running stopped" {
		t.Errorf("arrived: %s", got)
	}
	// One that is refused isn't sent again, and doesn't hold up the others.
	r.server.Refuse(func(q *http.Request) int {
		if tries.Add(1) == 100 {
			return http.StatusBadRequest
		}
		return 0
	})
	tries.Store(99)
	r.out.Put(protocol.Agent{Start: "start_2", State: protocol.Running})
	r.out.Put(protocol.Agent{Start: "start_2", State: protocol.Stopped})
	r.out.Empty(ctx)
	fake.Eventually(t, "the second", func() bool { return r.server.States("start_2") == "stopped" })
	if len(r.server.Hellos()) != 1 {
		t.Error("it connected again")
	}
}

func TestWhenThereIsNoUseInTryingAgain(t *testing.T) {
	r := begin(t, fake.Quick, func(s *fake.Server) { s.Know("") })
	if err := r.ends(t); !errors.Is(err, link.ErrLoggedOut) {
		t.Error(err)
	}
	r = begin(t, fake.Quick, func(s *fake.Server) { s.Refuse(func(*http.Request) int { return http.StatusConflict }) })
	if err := r.ends(t); !errors.Is(err, link.ErrTooOld) {
		t.Error(err)
	}
	// Also when it is only noticed with a message.
	r = begin(t, fake.Quick, nil)
	r.server.Connected(1)
	r.server.Know("")
	if err := r.ends(t); !errors.Is(err, link.ErrLoggedOut) {
		t.Error(err)
	}
}

func TestAnOlderCloudReady(t *testing.T) {
	for older := protocol.Oldest; older < protocol.Version; older++ {
		t.Run(fmt.Sprint(older), func(t *testing.T) { anOlderCloudReady(t, older) })
	}
}

func anOlderCloudReady(t *testing.T, older int) {
	r := begin(t, fake.Quick, func(s *fake.Server) { s.Speaks(older) })
	if hello := r.server.Connected(1); hello.Protocol != older {
		t.Errorf("%+v", hello)
	}
	r.server.Send(protocol.Stop{Start: "start_1"})
	fake.Eventually(t, "a message", func() bool { return len(r.got()) == 1 })
	// It is updated meanwhile
	r.server.Speaks(protocol.Version)
	r.server.Drop()
	if hello := r.server.Connected(2); hello.Protocol != protocol.Version {
		t.Errorf("%+v", hello)
	}
}

func TestLookingWithAnOlderCloudReady(t *testing.T) {
	for old := protocol.Oldest; old <= protocol.Version; old++ {
		server := fake.NewServer(t)
		server.Speaks(old)
		as, err := link.NewClient(server.URL, "", "0.3.0").Look(context.Background(), fake.Key)
		if err != nil || as.Account == "" {
			t.Errorf("%v: %+v, %v", old, as, err)
		}
	}
}

func TestPausesGrow(t *testing.T) {
	times := fake.Quick
	times.Pauses = []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond, 160 * time.Millisecond}
	var mu sync.Mutex
	var at []time.Time
	r := begin(t, times, func(s *fake.Server) {
		s.Refuse(func(*http.Request) int {
			mu.Lock()
			defer mu.Unlock()
			at = append(at, time.Now())
			return http.StatusBadGateway
		})
	})
	fake.Eventually(t, "six tries", func() bool { mu.Lock(); defer mu.Unlock(); return len(at) >= 6 })
	r.stop()
	mu.Lock()
	defer mu.Unlock()
	for i, least := range []time.Duration{10, 20, 40, 80, 80} {
		if pause := at[i+1].Sub(at[i]); pause < least*time.Millisecond {
			t.Errorf("pause %d was %v", i+1, pause)
		}
	}
}

func TestTooMuch(t *testing.T) {
	times := fake.Quick
	times.Wait = 300 * time.Millisecond
	var tries atomic.Int32
	start := time.Now()
	r := begin(t, times, func(s *fake.Server) {
		s.Refuse(func(*http.Request) int {
			if tries.Add(1) == 1 {
				return http.StatusTooManyRequests
			}
			return 0
		})
	})
	r.server.Connected(1)
	if waited := time.Since(start); waited < times.Wait {
		t.Errorf("waited only %v", waited)
	}
}

func TestRenewDoesNotWait(t *testing.T) {
	times := fake.Quick
	times.Pauses = []time.Duration{time.Hour}
	r := begin(t, times, nil)
	r.server.Connected(1)
	r.link.Renew()
	r.server.Connected(2)
	r.server.Drop()
	fake.Eventually(t, "a pause", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.status.State == link.Pausing })
	r.link.Renew()
	r.server.Connected(3)
}

func TestTheCredentialOnlyGoesToTheServer(t *testing.T) {
	elsewhere := fake.NewServer(t)
	elsewhere.Refuse(func(*http.Request) int { t.Error("followed it"); return 500 })
	server := fake.NewServer(t)
	server.Config.Handler = http.RedirectHandler(elsewhere.URL+"/api/outpost/setup/look", http.StatusTemporaryRedirect)
	if _, err := link.NewClient(server.URL, credential, "0.1.0").Look(context.Background(), fake.Key); err == nil {
		t.Error("no error")
	}
}
