package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// logins is a computer with made-up logins, and ~/dev as the folder of the agents.
func logins(t *testing.T) (s Store, home, dev string) {
	s = store(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	home = resolved(home)
	for _, file := range []string{".aws/credentials", ".aws/config", ".npmrc", ".ssh/id", ".claude/.credentials.json", ".claude.json", "settings/credential", "dev/shop/.env", "keys/deploy"} {
		file = filepath.Join(home, filepath.FromSlash(file))
		os.MkdirAll(filepath.Dir(file), 0o700)
		if err := os.WriteFile(file, []byte("SECRET"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dev = filepath.Join(home, "dev")
	if _, err := s.Change(func(now *Settings) error { now.CommonFolder = dev; return nil }); err != nil {
		t.Fatal(err)
	}
	return s, home, dev
}

func TestWhatCanBeALogin(t *testing.T) {
	s, home, _ := logins(t)
	for _, good := range []string{".aws", ".aws/credentials", ".npmrc", "keys/deploy"} {
		want := filepath.Join(home, filepath.FromSlash(good))
		if got, err := s.Login(want); err != nil || got != want {
			t.Errorf("%s: %s, %v", good, got, err)
		}
	}
	for _, bad := range []string{"", "..", "nowhere", ".claude", ".claude/.credentials.json", ".claude.json", "settings", "settings/credential", "dev", "dev/shop", "dev/shop/.env"} {
		if got, err := s.Login(filepath.Join(home, filepath.FromSlash(bad))); err == nil {
			t.Errorf("%q can be a login: %s", bad, got)
		}
	}
	if got, err := s.Login(filepath.VolumeName(home) + string(filepath.Separator)); err == nil {
		t.Error("everything can be a login:", got)
	}
	if runtime.GOOS != "windows" {
		for link, to := range map[string]string{"to-claude": ".claude", "to-home": ".", "to-settings": "settings/credential"} {
			os.Symlink(filepath.Join(home, to), filepath.Join(home, link))
			if got, err := s.Login(filepath.Join(home, link)); err == nil {
				t.Errorf("%s can be a login: %s", link, got)
			}
		}
		os.Symlink(filepath.Join(home, ".aws"), filepath.Join(home, "to-aws"))
		if got, _ := s.Login(filepath.Join(home, "to-aws")); got != filepath.Join(home, ".aws") {
			t.Error("a link is kept as it is:", got)
		}
	}
}

func TestOpenedLogins(t *testing.T) {
	s, home, dev := logins(t)
	aws, key, npm := filepath.Join(home, ".aws"), filepath.Join(home, ".aws", "credentials"), filepath.Join(home, ".npmrc")
	change := func(do func(*Settings) error) Settings {
		t.Helper()
		now, err := s.Change(do)
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	change(func(now *Settings) error { return now.AddLogin(key) })
	has := func(want ...string) {
		t.Helper()
		if now, err := s.Load(); err != nil || !slices.Equal(now.Logins, want) {
			t.Errorf("%v, %v", now.Logins, err)
		}
	}
	has(key)
	change(func(now *Settings) error { return now.AddLogin(aws) })
	change(func(now *Settings) error { return now.AddLogin(key) })
	has(aws) // the file is a part of it
	now := change(func(now *Settings) error { return now.AddLogin(npm) })
	has(aws, npm)
	if found := s.Found(now); len(found) != 0 {
		t.Errorf("offered what is open: %v", found)
	}
	if found := s.Found(Settings{CommonFolder: dev}); len(found) != 2 || resolved(found[0].Path) != aws || found[1].Of != "npm" {
		t.Errorf("%v", found)
	}

	// What is gone or leads elsewhere stays closed, and the settings can still be read.
	why := ""
	open := func() []string {
		why = ""
		return s.OpenLogins(now, func(path string, err error) { why += filepath.Base(path) + ": " + err.Error() })
	}
	if got := open(); !slices.Equal(got, []string{aws, npm}) || why != "" {
		t.Error(got, why)
	}
	// One that is in the folder of the agents now stays closed: they can read it anyway, and it is said so
	if got := s.OpenLogins(Settings{CommonFolder: home, Logins: []string{npm}}, func(path string, err error) { why = err.Error() }); len(got) != 0 ||
		!strings.Contains(why, "read and change it anyway") {
		t.Error(got, why)
	}
	if got := now.LoginsIn(home); !slices.Equal(got, []string{aws, npm}) || len(now.LoginsIn(dev)) != 0 {
		t.Error("which logins are in a folder:", got)
	}
	os.Remove(npm)
	if got := open(); !slices.Equal(got, []string{aws}) || !strings.Contains(why, ".npmrc") {
		t.Error(got, why)
	}
	if runtime.GOOS != "windows" {
		os.Symlink(filepath.Join(home, ".ssh", "id"), npm)
		if got := open(); !slices.Equal(got, []string{aws}) || !strings.Contains(why, "somewhere else") {
			t.Error(got, why)
		}
	}
	change(func(now *Settings) error { _, err := now.RemoveLogin(npm); return err })
	has(aws)
	if _, err := s.Change(func(now *Settings) error { _, err := now.RemoveLogin(npm); return err }); err == nil {
		t.Error("closed twice")
	}
}

func TestLinkedLogins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a permission there")
	}
	s, home, dev := logins(t)
	plain, _ := os.UserHomeDir()
	os.Mkdir(filepath.Join(home, "dot"), 0o700)
	for _, name := range []string{"aws", "npmrc"} {
		if err := os.Rename(filepath.Join(home, "."+name), filepath.Join(home, "dot", name)); err != nil {
			t.Fatal(err)
		}
		os.Symlink(filepath.Join(home, "dot", name), filepath.Join(home, "."+name))
	}
	for path, at := range map[string]string{"dot/aws": ".aws", "dot/aws/credentials": ".aws/credentials", "keys/deploy": ""} {
		path = filepath.Join(home, path)
		want := []string{path}
		if at != "" {
			want = append(want, filepath.Join(plain, at))
		}
		if got := s.OpenLogins(Settings{CommonFolder: dev, Logins: []string{path}}, func(path string, why error) { t.Error(path, why) }); !slices.Equal(got, want) {
			t.Error(got, want)
		}
	}
}

func TestBrokenLogins(t *testing.T) {
	s, home, _ := logins(t)
	q := func(path string) string { return `"` + filepath.ToSlash(filepath.Join(home, path)) + `"` }
	for what, list := range map[string]string{"not a full path": `".aws"`, "a part of another": q(".aws") + "," + q(".aws/config"), "twice": q(".aws") + "," + q(".aws")} {
		private.Write(s.File(), []byte(`{"version":2,"folder":`+q("dev")+`,"logins":[`+list+`]}`))
		if _, err := s.Load(); err == nil {
			t.Errorf("%s was read", what)
		}
	}
}

func TestNeedsLogins(t *testing.T) {
	s := Defaults()
	s.Permissions.Deploy = protocol.Never
	if s.NeedsLogins() {
		t.Error("with Never")
	}
	s.Permissions.Deploy = protocol.Ask
	if !s.NeedsLogins() {
		t.Error("not with Ask")
	}
	s.Sandbox = protocol.SandboxOff
	if s.NeedsLogins() {
		t.Error("without the sandbox")
	}
}

func TestTyped(t *testing.T) {
	_, home, _ := logins(t)
	plain, _ := os.UserHomeDir()
	for typed, want := range map[string]string{"~/.aws": filepath.Join(plain, ".aws"), "~": plain, "keys/../x": filepath.Join(home, "x"), "~other": filepath.Join(home, "~other")} {
		if got := Typed(home, typed); got != want {
			t.Errorf("%s: %s", typed, got)
		}
	}
	if !ForGit(filepath.Join(home, ".ssh", "id")) || ForGit(filepath.Join(home, ".aws")) {
		t.Error("which ones are for Git")
	}
}

func TestLoginsByTheirNames(t *testing.T) {
	s, home, _ := logins(t)
	at := func(p string) string { return filepath.Join(home, filepath.FromSlash(p)) }
	of := func(name string) string {
		t.Helper()
		now, err := s.Load()
		if err != nil {
			t.Fatal(err)
		}
		places, err := s.LoginsOf(now, name)
		if err != nil && len(places) > 0 {
			t.Errorf("%s: %v and %v", name, places, err)
		}
		if errors.Is(err, ErrNoLogin) {
			return "none"
		} else if err != nil {
			return "closed"
		}
		return strings.Join(places, " ")
	}
	for name, want := range map[string]string{"AWS": at(".aws"), "npm": at(".npmrc"), "Azure": "none", "": "none", "Git": "none", "GitHub": "none", at(".aws"): "none", ".aws": "none", "~/.ssh": "none"} {
		if got := of(name); got != want {
			t.Errorf("%q is %s, not %s", name, got, want)
		}
	}
	for _, name := range LoginNames() {
		if strings.ContainsAny(name, `/\,`) || strings.Contains(name, "Git") {
			t.Errorf("an agent can't ask for %q", name)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	// Links to what isn't only that login
	os.MkdirAll(at(".config"), 0o700)
	os.MkdirAll(at(".kube"), 0o700)
	for from, to := range map[string]string{".azure": ".ssh", ".config/gcloud": "settings", ".pulumi": ".claude", ".kube/config": ".claude/.credentials.json", ".fly": "dev/shop"} {
		if err := os.Symlink(at(to), at(from)); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(at("dev/shop/config.yml"), nil, 0o600)
	for _, name := range []string{"Azure", "Google Cloud", "Kubernetes", "Fly.io"} {
		if got := of(name); got != "closed" {
			t.Errorf("%s: %s", name, got)
		}
	}
	// One that is kept elsewhere is there twice
	os.MkdirAll(at("dotfiles"), 0o700)
	if err := errors.Join(os.Rename(at(".aws"), at("dotfiles/aws")), os.Symlink(at("dotfiles/aws"), at(".aws"))); err != nil {
		t.Fatal(err)
	}
	named, _ := os.UserHomeDir() // on a Mac, the temporary folder is behind a link itself
	if got := of("AWS"); got != at("dotfiles/aws")+" "+filepath.Join(named, ".aws") {
		t.Error(got)
	}
}
