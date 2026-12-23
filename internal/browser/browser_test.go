package browser

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type pretended struct {
	visits, fronts atomic.Int32
	done           chan struct{}
	once           sync.Once
}

func (p *pretended) visit(int) error       { p.visits.Add(1); return nil }
func (p *pretended) front() error          { p.fronts.Add(1); return nil }
func (p *pretended) gone() <-chan struct{} { return p.done }
func (p *pretended) close()                { p.once.Do(func() { close(p.done) }) }

type servers struct{ asked atomic.Int32 }

func (*servers) Ports() []int { return []int{41000, 41001} }
func (s *servers) Dial(_ context.Context, port int) (net.Conn, error) {
	s.asked.Add(1)
	if port == 41001 {
		return nil, errors.New("nothing there")
	}
	a, b := net.Pipe()
	b.Close()
	return a, nil
}

func TestWhenAWindowOpens(t *testing.T) {
	var opened []*pretended
	b := New(Config{Dir: filepath.Join(t.TempDir(), "window"), Log: t.Logf})
	b.start = func(context.Context, Config, Server, int) (window, error) {
		time.Sleep(20 * time.Millisecond)
		opened = append(opened, &pretended{done: make(chan struct{})})
		return opened[len(opened)-1], nil
	}
	count := func(want int) {
		t.Helper()
		if len(opened) != want {
			t.Fatalf("%d windows were opened, not %d", len(opened), want)
		}
	}
	if _, err := b.Show(41000); err == nil {
		t.Error("it opened without an agent")
	}
	b.Attach(&servers{})
	for _, port := range []int{0, -1, 80, 5432, 40999, 41002, 41000 + 65536} {
		if _, err := b.Show(port); err == nil || !strings.Contains(err.Error(), "isn't one of your ports") {
			t.Errorf("%d: %v", port, err)
		}
	}
	if b.Asked() {
		t.Error("there is no page yet")
	}
	if _, err := b.Show(41001); err == nil || !strings.Contains(err.Error(), "nothing answers") {
		t.Error(err)
	}
	count(0)

	// Many at once
	var all sync.WaitGroup
	for range 30 {
		all.Go(func() {
			if _, err := b.Show(41000); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	count(1)
	if n := opened[0].visits.Load(); n != 0 {
		t.Error("the page was loaded again", n, "times")
	}
	b.visited = time.Now().Add(-often)
	b.Show(41000)
	b.Show(41000)
	if n := opened[0].visits.Load(); n != 1 {
		t.Error("the page was loaded again", n, "times")
	}
	if err := b.Open(); err != nil || opened[0].fronts.Load() != 1 {
		t.Error("the menu didn't bring it to the front:", err)
	}

	// The person closes it
	ends := func(w *pretended) {
		t.Helper()
		w.close()
		for range 200 {
			b.mu.Lock()
			is := b.window == nil
			b.mu.Unlock()
			if is {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("it still counts as open")
	}
	ends(opened[0])
	for range 3 {
		if _, err := b.Show(41000); !errors.Is(err, ErrClosed) {
			t.Error(err)
		}
	}
	count(1)
	b.Heard()
	b.Show(41000)
	count(2)
	ends(opened[1])
	if err := b.Open(); err != nil {
		t.Error(err)
	}
	count(3)

	// The agent ends, and is started again in the same chat
	ends(opened[2])
	b.Detach()
	if b.Asked() || b.Open() == nil {
		t.Error("there is a page without an agent")
	}
	b.Attach(&servers{})
	if _, err := b.Show(41000); !errors.Is(err, ErrClosed) {
		t.Error("an agent opened it again by ending:", err)
	}
	b.Heard()
	b.Show(41000)
	count(4)
	b.Detach()
	select {
	case <-opened[3].done:
	default:
		t.Error("the window stayed after its agent")
	}
}
