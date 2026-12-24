package app

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// opens is a desktop with a window.
type opens struct {
	noIcon
	fronts chan string
	fails  error
}

func (o *opens) Front(token string) error { o.fronts <- token; return o.fails }

// counts says how often Outpost was started.
type counts struct {
	*service
	starts atomic.Int32
}

func (c *counts) Install(program string) error { c.starts.Add(1); return c.service.Install(program) }

type entries struct {
	program string
	removed bool
}

func (e *entries) Add(program string) error { e.program = program; return nil }
func (e *entries) Remove() error            { e.removed = true; return nil }

func TestOpen(t *testing.T) {
	r := set(t)
	var told []string
	starts, place, window := &counts{service: r.service}, &entries{}, &opens{fronts: make(chan string, 9)}
	r.Service, r.Apps, r.Icon = starts, place, window
	r.Tell = func(title, text string) error { told = append(told, title+": "+text); return nil }
	r.service.app = r.App
	r.service.app.Out = io.Discard
	t.Setenv("DESKTOP_STARTUP_ID", "")

	// Before it is set up, it says so where the person sees it, and leaves nothing behind
	if _, err := r.do("open"); err == nil || len(told) != 1 || !strings.Contains(told[0], "isn’t set up") || starts.starts.Load() != 0 {
		t.Errorf("%v, %q", err, told)
	}
	if _, err := os.Stat(r.Store.Folder); err == nil {
		t.Error("it made the folder of the settings")
	}

	r.person.Answers <- ask.Yes
	if _, err := r.install("--new-chat", "ask"); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	if place.program != r.Program {
		t.Errorf("among the apps is %q", place.program)
	}

	// It runs: its window opens, with what the desktop gave to the one that was pressed
	before := starts.starts.Load()
	t.Setenv("XDG_ACTIVATION_TOKEN", "token-1")
	r.must("open")
	if got := <-window.fronts; got != "token-1" || starts.starts.Load() != before {
		t.Errorf("%q, and started %d times", got, starts.starts.Load()-before)
	}
	window.fails = errors.New("WebKitGTK is missing")
	if _, err := r.do("open"); err == nil || len(told) != 2 || told[1] != "Outpost can’t open: WebKitGTK is missing" {
		t.Errorf("%v, %q", err, told)
	}
	<-window.fronts
	window.fails = nil

	// Whatever else is said along with it, nothing is answered and nothing else comes back
	r.server.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Name: "Why?", Product: fake.Product, Key: fake.Key, Lasts: 600_000})
	fake.Eventually(t, "it waits", func() bool { return r.server.States("start_1") == "waiting" })
	says := func(text string) string {
		line, err := net.Dial("unix", r.Store.Socket())
		if err != nil {
			t.Fatal(err)
		}
		defer line.Close()
		io.WriteString(line, text)
		line.(*net.UnixConn).CloseWrite()
		said, _ := io.ReadAll(line)
		return string(said)
	}
	var said struct {
		State struct{ Agents []any }
		Done  bool
	}
	back := says(`{"do":"front","about":"start_1","yes":true,"token":"token-2"}`)
	if err := json.Unmarshal([]byte(back), &said, json.MatchCaseInsensitiveNames(true)); err != nil || said.Done || len(said.State.Agents) > 0 {
		t.Errorf("%v: %s", err, back)
	}
	if got := <-window.fronts; got != "token-2" {
		t.Error(got)
	}
	for _, text := range []string{`{"do":"front","answer":"yes"}`, `{"do":"front"}{"do":"decide","about":"start_1","yes":true}`} {
		if back := says(text); back != "" {
			t.Errorf("%s: %s", text, back)
		}
	}
	if got := r.server.States("start_1"); got != "waiting" || len(window.fronts) > 0 {
		t.Error("something else happened:", got, len(window.fronts))
	}

	// It doesn't run: it is started once, and then the window opens
	r.must("stop")
	r.service.over.Wait()
	before = starts.starts.Load()
	r.must("open")
	if got := <-window.fronts; got != "token-1" || starts.starts.Load() != before+1 {
		t.Errorf("%q, and started %d times", got, starts.starts.Load()-before)
	}
	r.server.Connected(2)

	r.must("uninstall")
	r.service.over.Wait()
	if !place.removed {
		t.Error("it is still among the apps")
	}
}
