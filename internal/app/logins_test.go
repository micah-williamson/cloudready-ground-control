package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-ground-control/internal/ask"
)

// secret puts a made-up login in the home folder of the test.
func (r *trial) secret(name string) string {
	r.t.Helper()
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, name)
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, []byte("MADE-UP-SECRET"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return path
}

func (r *trial) open() []string {
	r.t.Helper()
	now, err := r.Store.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	names := []string{}
	for _, path := range now.Logins {
		names = append(names, filepath.Base(path))
	}
	return names
}

func (r *trial) opens(want ...string) {
	r.t.Helper()
	if got := r.open(); !slices.Equal(got, want) {
		r.t.Errorf("open are %v, and not %v", got, want)
	}
}

func TestLogins(t *testing.T) {
	r := set(t)
	key := r.secret(".aws/credentials")
	r.secret(".ssh/id")
	if _, err := r.do("logins"); err == nil {
		t.Error("there are no settings yet")
	}
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	has(t, r.must("logins"), "read for deploying:\n  nothing", ".aws", "AWS")
	r.opens()

	// Nothing is opened without a yes.
	r.person.Answers <- ask.No
	if _, err := r.do("logins", "--add", "~/.aws"); err == nil {
		t.Error("opened after a no")
	}
	r.person.Answers <- ask.None
	if _, err := r.do("logins", "--add", "~/.aws"); err == nil {
		t.Error("opened without an answer")
	}
	desktop := r.Desktop
	r.Desktop = ask.Nobody{}
	if _, err := r.do("logins", "--add", "~/.aws"); err == nil {
		t.Error("opened with nobody there")
	}
	r.Desktop = desktop
	r.opens()

	asked := len(r.person.Asked())
	for _, bad := range []string{"~", "~/nowhere", "~/settings", r.Folder, ""} {
		if _, err := r.do("logins", "--add", bad); err == nil {
			t.Errorf("%q was opened", bad)
		}
	}
	if _, err := r.do("logins", "--product", "Shop", "--add", "~/.aws"); err == nil {
		t.Error("opened with a flag that there isn't")
	}
	if len(r.person.Asked()) != asked {
		t.Error("asked about something that can't be done")
	}

	r.person.Answers <- ask.Yes
	has(t, r.must("logins", "--add", "~/.aws"), ".aws", "from now on")
	q := r.person.Asked()[asked]
	has(t, q.Text, "Agents can then read", filepath.Join("~", ".aws"))
	if strings.Contains(q.Text, "Git") {
		t.Error(q.Text)
	}
	r.opens(".aws")
	r.person.Answers <- ask.Yes
	r.must("logins", "--add", "~/.ssh")
	has(t, r.person.Asked()[asked+1].Text, "push to main")
	r.must("logins", "--remove", "~/.ssh")
	r.opens(".aws")

	os.RemoveAll(filepath.Dir(key))
	has(t, r.must("logins"), "stays closed")
	r.must("logins", "--remove", "~/.aws")
	r.opens()

	log, _ := os.ReadFile(r.Store.Log())
	has(t, string(log), "Opened "+filepath.Join("~", ".aws")+" for deploying", "Closed ")
	if strings.Contains(string(log), "MADE-UP-SECRET") {
		t.Error("what is in a login is in the log")
	}
}

func TestLoginsAreAskedForWithDeploy(t *testing.T) {
	if noSandbox() {
		t.Skip("nothing is closed without a sandbox")
	}
	r := set(t)
	r.secret(".aws/credentials")
	r.secret(".npmrc")
	r.person.Answers <- ask.Yes
	said, err := r.install("--deploy", "ask") // with no terminal it only says how
	if err != nil {
		t.Fatal(err)
	}
	has(t, said, "ground-control logins")
	r.opens()

	r.Terminal = typing("3\n") // none of the two
	has(t, r.must("permissions", "--deploy", "allow"), "ground-control logins")
	r.opens()
	r.Terminal = typing("") // no answer
	r.must("permissions", "--deploy", "ask")
	r.opens()
	r.Terminal = typing("1\n")
	if said := r.must("permissions", "--commit", "ask"); strings.Contains(said, "Logins are closed") {
		t.Error("asked although Deploy is as it was")
	}
	r.must("permissions", "--deploy", "never")
	r.must("permissions", "--sandbox", "off")
	r.must("permissions", "--deploy", "allow")
	r.opens()
	has(t, r.must("logins"), "The sandbox is off")
	r.must("permissions", "--sandbox", "on") // the same answer each time: the first of those that are left
	r.opens(".aws", ".npmrc")
	has(t, r.must("logins"), "every command")

	// There is one now, so nobody is asked. The others hear what it means.
	r.must("logins", "--remove", "~/.npmrc")
	has(t, r.must("permissions", "--deploy", "ask"), "that you allow can read the logins")
	has(t, r.must("permissions", "--deploy", "allow"), "Every command of an agent can read the logins")
	r.opens(".aws")

	// They belong to the computer, so they stay when the folder changes. One that is in the new folder can be read at any time, which is said.
	deploy := r.secret("keys/deploy")
	r.person.Answers <- ask.Yes
	r.must("logins", "--add", deploy)
	r.person.Answers <- ask.Yes
	r.must("folder", "~/keys")
	asked := r.person.Asked()
	has(t, asked[len(asked)-1].Text, "agents can read them at any time: "+filepath.Join("~", "keys", "deploy"))
	r.opens(".aws", "deploy")
	has(t, r.must("logins"), "stays closed")

	// CloudReady hears nothing of it.
	for _, h := range r.server.Hellos() {
		if strings.Contains(h.Folder, ".aws") || strings.Contains(h.Folder, ".npmrc") {
			t.Error("CloudReady was told", h.Folder)
		}
	}
}
