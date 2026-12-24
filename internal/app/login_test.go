package app

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func installed(t *testing.T) *trial {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install("--deploy", "ask"); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	return r
}

func (r *trial) loggedOut() {
	r.t.Helper()
	if found, err := r.Store.Credential(); found != "" || err != nil {
		r.t.Errorf("there is still a credential, or %v", err)
	}
}

func TestLogOutAndInAgain(t *testing.T) {
	r := installed(t)
	first := r.server.Known()
	r.server.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Name: "Why?", Product: fake.Product, Key: fake.Key, Lasts: 600_000})
	agent := r.Runner.(*fake.Runner).Agent(t, 1)
	has(t, r.must("logout"), "is logged out", "folder and permissions stay")
	r.loggedOut()
	if agent.Ctx.Err() == nil {
		t.Error("the agent still runs")
	}
	if r.server.Known() != "" {
		t.Error("the login still counts in CloudReady")
	}
	has(t, r.must("status"), "Not logged in", "outpost login", "Shop: "+filepath.Join("~", "shop"))
	has(t, r.must("logout"), "isn't logged in")

	go r.server.Answer("sam@example.com")
	has(t, r.must("login"), fake.Code, r.server.URL+"/app/login/login_1", "as sam@example.com", "that it had", "Connected to CloudReady")
	if !slices.Equal(r.opened, []string{r.server.URL + "/app/login/login_1"}) {
		t.Errorf("opened %v", r.opened)
	}
	hello := r.server.Connected(2)
	if r.works() != filepath.Join("~", "shop") || hello.Permissions.Deploy != protocol.Ask {
		t.Errorf("%+v", hello)
	}
	if now := r.server.Known(); now == first || now == "" {
		t.Error("it isn't a new credential")
	}
	if _, err := r.do("login"); err == nil || r.server.Known() == "" {
		t.Error("logged in twice")
	}
}

func TestAnotherAccountKeepsTheFolder(t *testing.T) {
	r := installed(t)
	r.must("logout")
	if _, err := r.Store.Change(func(s *settings.Settings) error { s.Products[0].Others = protocol.Yes; return nil }); err != nil {
		t.Fatal(err)
	}
	r.server.RunBy("person_kim")
	go r.server.Answer("kim@example.com")
	has(t, r.must("login"), "as kim@example.com", "that it had")
	hello := r.server.Connected(2)
	if r.works() != filepath.Join("~", "shop") || hello.Permissions.Deploy != protocol.Ask {
		t.Errorf("%+v", hello)
	}
	now, err := r.Store.Load()
	if err != nil || now.Account != "kim@example.com" || filepath.Base(now.CommonFolder) != "shop" || now.Products[0].Others != protocol.No {
		t.Errorf("%+v, %v", now, err)
	}
	r.server.Send(protocol.Start{By: protocol.Person{ID: "person_kim", Name: "Kim"}, Own: true, Start: "start_9", Chat: "chat_9", Name: "", Product: fake.Product, Key: fake.Key, Lasts: 600_000})
	fake.Eventually(t, "it runs", func() bool {
		return r.server.States("start_9") == "starting running"
	})
}

func TestLogOutWithoutAConnection(t *testing.T) {
	for _, running := range []bool{true, false} {
		r := installed(t)
		if !running {
			r.must("stop")
		}
		r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
		r.server.Drop()
		has(t, r.must("logout"), "is logged out", "couldn't be told", "Disconnect")
		r.loggedOut()
		if r.server.Known() == "" {
			t.Error("this test has no lost connection")
		}
		r.server.Refuse(nil)
		hellos := len(r.server.Hellos())
		fake.Never(t, "it connects with the old credential", func() bool { return len(r.server.Hellos()) > hellos })
	}
}

func TestALoginThatDoesNotGoOn(t *testing.T) {
	r := set(t)
	if _, err := r.do("login"); err == nil || len(r.opened) > 0 {
		t.Error("logged in without a setup")
	}
	r = installed(t)
	r.must("logout")

	go r.server.Answer("")
	if _, err := r.do("login"); err == nil {
		t.Error("logged in after a no")
	}
	r.loggedOut()

	ctx, stop := context.WithCancel(t.Context())
	go func() { r.server.Asked(); stop() }()
	if err := r.Do(ctx, []string{"login"}); err == nil {
		t.Error("logged in after it was cancelled here")
	}
	r.loggedOut()
	if r.server.Asking() {
		t.Error("someone can still say yes")
	}

	// CloudReady answers with an error for a moment, and there is no browser.
	r.Open = func(string) error { return errors.New("no screen") }
	go func() {
		r.server.Asked()
		r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
		time.Sleep(50 * time.Millisecond)
		r.server.Refuse(nil)
		r.server.Answer("sam@example.com")
	}()
	has(t, r.must("login"), "No browser", "/app/login/login_1", fake.Code)
}
