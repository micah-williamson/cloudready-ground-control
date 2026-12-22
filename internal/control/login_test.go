package control_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/ask"
	"github.com/micah-williamson/cloudready-ground-control/internal/fake"
	"github.com/micah-williamson/cloudready-ground-control/internal/link"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

func sam(s *settings.Settings) { s.Account = "sam@example.com" }

// browser remembers what was opened.
type browser chan string

func (b browser) open(address string) error { b <- address; return nil }

func (r *trial) out() {
	r.t.Helper()
	fake.Eventually(r.t, "logged out", func() bool { s := r.Look(); return s.Link.State == link.LoggedOut && len(s.Agents) == 0 })
	if found, _ := r.store.Credential(); found != "" {
		r.t.Error("the credential is still there")
	}
}

func TestLogOutAndInFromTheMenu(t *testing.T) {
	r := set(t, sam)
	b := make(browser, 10)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.runner.Agent(t, 1)
	r.LogOut(b.open)
	r.out()
	fake.Eventually(t, "CloudReady knows", func() bool { return r.server.Known() == "" })
	if len(r.person.Asked()) > 0 {
		t.Errorf("asked %+v", r.person.Asked())
	}

	r.LogIn(b.open)
	page := r.server.URL + "/app/login/login_1"
	if got := <-b; got != page {
		t.Error(got)
	}
	fake.Eventually(t, "the code is there", func() bool { return r.Look().Notice == "The code is "+fake.Code && r.person.Open() == 1 })
	if q := r.person.Asked()[0]; !strings.Contains(q.Text, fake.Code) {
		t.Errorf("%+v", q)
	}
	r.LogIn(b.open) // once more opens the page again, and isn't another login
	r.person.Answers <- ask.Yes
	for range 2 {
		if got := <-b; got != page {
			t.Error(got)
		}
	}
	r.server.Answer("sam@example.com")
	if hello := r.server.Connected(2); len(hello.Products) != 1 {
		t.Errorf("%+v", hello)
	}
	fake.Eventually(t, "nothing is on the screen", func() bool { return r.person.Open() == 0 && r.Look().Notice == "" })
}

func TestCancelALoginFromTheMenu(t *testing.T) {
	r := set(t, sam)
	b := make(browser, 10)
	r.server.Connected(1)
	r.LogOut(b.open)
	r.out()
	r.LogIn(b.open)
	r.server.Asked()
	r.person.Answers <- ask.No
	fake.Eventually(t, "it is taken back", func() bool { return !r.server.Asking() && r.Look().Notice == "" })
	r.out()

	fake.Eventually(t, "another one", func() bool { r.LogIn(b.open); return r.server.Asking() })
	r.quit() // ends it as well
	if r.server.Asking() {
		t.Error("someone can still say yes")
	}
}

func TestNoConnectionInTheMenu(t *testing.T) {
	r := set(t, sam)
	b := make(browser, 10)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.runner.Agent(t, 1)
	r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	r.server.Drop()
	r.person.Answers <- ask.Yes
	r.LogOut(b.open)
	r.out()
	if got := <-b; got != r.server.URL+"/app/account" || !strings.Contains(r.Look().Notice, "Disconnect") {
		t.Errorf("%s, %+v", got, r.Look().Notice)
	}
	hellos := len(r.server.Hellos())
	r.server.Refuse(nil)
	fake.Never(t, "it connects with the old credential", func() bool { return len(r.server.Hellos()) > hellos })

	r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	r.LogIn(b.open)
	fake.Eventually(t, "it says so", func() bool { return r.person.Open() == 1 && r.Look().Notice == "Couldn’t log in" })
	r.server.Refuse(nil)
	r.LogIn(b.open)
	r.server.Answer("sam@example.com")
	r.server.Connected(hellos + 1)
}

// An update can be needed while agents run. Logging out has to stop them then too.
func TestLogOutWhileTheProtocolIsTooOld(t *testing.T) {
	r := set(t, sam)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.runner.Agent(t, 1)
	r.server.Refuse(func(q *http.Request) int {
		if strings.HasSuffix(q.URL.Path, "/connection") {
			return http.StatusConflict
		}
		return 0
	})
	r.server.Drop()
	fake.Eventually(t, "too old", func() bool { return r.Look().Link.State == link.TooOld })
	r.LogOut(make(browser, 1).open)
	r.out()
}
