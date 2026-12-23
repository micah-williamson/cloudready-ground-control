package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-ground-control/internal/private"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
)

// logins is a computer with made-up logins, and a product in ~/dev/shop.
func logins(t *testing.T) (s Store, home string, products []Product) {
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
	return s, home, []Product{{ID: "prod_1", Name: "Shop", Folders: []string{filepath.Join(home, "dev", "shop")}}}
}

func TestWhatCanBeALogin(t *testing.T) {
	s, home, products := logins(t)
	for _, good := range []string{".aws", ".aws/credentials", ".npmrc", "keys/deploy"} {
		want := filepath.Join(home, filepath.FromSlash(good))
		if got, err := s.Login(want, products); err != nil || got != want {
			t.Errorf("%s: %s, %v", good, got, err)
		}
	}
	for _, bad := range []string{"", "..", "nowhere", ".claude", ".claude/.credentials.json", ".claude.json", "settings", "settings/credential", "dev", "dev/shop", "dev/shop/.env"} {
		if got, err := s.Login(filepath.Join(home, filepath.FromSlash(bad)), products); err == nil {
			t.Errorf("%q can be a login: %s", bad, got)
		}
	}
	if got, err := s.Login(filepath.VolumeName(home)+string(filepath.Separator), products); err == nil {
		t.Error("everything can be a login:", got)
	}
	if runtime.GOOS != "windows" {
		for link, to := range map[string]string{"to-claude": ".claude", "to-home": ".", "to-settings": "settings/credential"} {
			os.Symlink(filepath.Join(home, to), filepath.Join(home, link))
			if got, err := s.Login(filepath.Join(home, link), products); err == nil {
				t.Errorf("%s can be a login: %s", link, got)
			}
		}
		os.Symlink(filepath.Join(home, ".aws"), filepath.Join(home, "to-aws"))
		if got, _ := s.Login(filepath.Join(home, "to-aws"), products); got != filepath.Join(home, ".aws") {
			t.Error("a link is kept as it is:", got)
		}
	}
}

func TestLoginsOfAProduct(t *testing.T) {
	s, home, products := logins(t)
	aws, key, npm := filepath.Join(home, ".aws"), filepath.Join(home, ".aws", "credentials"), filepath.Join(home, ".npmrc")
	change := func(do func(*Settings) error) Settings {
		t.Helper()
		now, err := s.Change(do)
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	change(func(now *Settings) error { now.Products = products; return now.AddLogin("prod_1", key) })
	has := func(want ...string) {
		t.Helper()
		if now, err := s.Load(); err != nil || !slices.Equal(now.Products[0].Logins, want) {
			t.Errorf("%v, %v", now.Products, err)
		}
	}
	has(key)
	change(func(now *Settings) error { return now.AddLogin("prod_1", aws) })
	change(func(now *Settings) error { return now.AddLogin("prod_1", key) })
	has(aws) // the file is a part of it
	now := change(func(now *Settings) error { return now.AddLogin("prod_1", npm) })
	has(aws, npm)
	if now.AddLogin("prod_2", aws) == nil {
		t.Error("opened for a product without a folder")
	}
	if found := s.Found(now, "prod_1"); len(found) != 0 {
		t.Errorf("offered what is open: %v", found)
	}
	if found := s.Found(now, "prod_2"); len(found) != 2 || resolved(found[0].Path) != aws || found[1].Of != "npm" {
		t.Errorf("%v", found)
	}

	// What is gone or leads elsewhere stays closed, and the settings can still be read.
	why := ""
	open := func() []string {
		why = ""
		return s.OpenLogins(now, "prod_1", func(path string, err error) { why += filepath.Base(path) + ": " + err.Error() })
	}
	if got := open(); !slices.Equal(got, []string{aws, npm}) || why != "" {
		t.Error(got, why)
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
	change(func(now *Settings) error { _, err := now.RemoveLogin("prod_1", npm); return err })
	has(aws)
	if _, err := s.Change(func(now *Settings) error { _, err := now.RemoveLogin("prod_1", npm); return err }); err == nil {
		t.Error("closed twice")
	}
}

func TestLinkedLogins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a permission there")
	}
	s, home, products := logins(t)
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
		products[0].Logins = []string{path}
		want := []string{path}
		if at != "" {
			want = append(want, filepath.Join(plain, at))
		}
		if got := s.OpenLogins(Settings{Products: products}, "prod_1", func(path string, why error) { t.Error(path, why) }); !slices.Equal(got, want) {
			t.Error(got, want)
		}
	}
}

func TestBrokenLogins(t *testing.T) {
	s, home, _ := logins(t)
	q := func(path string) string { return `"` + filepath.ToSlash(filepath.Join(home, path)) + `"` }
	for what, list := range map[string]string{"not a full path": `".aws"`, "a part of another": q(".aws") + "," + q(".aws/config"), "twice": q(".aws") + "," + q(".aws")} {
		private.Write(s.File(), []byte(`{"version":1,"products":[{"id":"prod_1","name":"Shop","folders":[`+q("dev/shop")+`],"logins":[`+list+`]}]}`))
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
