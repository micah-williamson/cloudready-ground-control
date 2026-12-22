package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/private"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

func store(t *testing.T) Store {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return Store{filepath.Join(home, "settings")}
}

func TestDefaultsAreThoseOfTheSpec(t *testing.T) {
	want := protocol.Permissions{NewChat: "allow", Edit: "allow", Commands: "allow", Internet: "allow", Commit: "allow", PullRequest: "allow",
		PushMain: "never", Deploy: "never"}
	if s := Defaults(); s.Permissions != want || s.Sandbox != protocol.SandboxOn || s.MostAgents != 6 || s.BrowserLocalhost != OwnPorts || s.BrowserInternet != protocol.Never {
		t.Errorf("%+v", s)
	}
}

func TestEachChoiceSetsItsOwn(t *testing.T) {
	for i, c := range Choices {
		s := Defaults()
		other := c.Values[len(c.Values)-1]
		if other == c.Default {
			other = c.Values[0]
		}
		if err := c.Set(&s, string(other)); err != nil {
			t.Error(err)
		}
		for j, d := range Choices {
			if want := map[bool]protocol.Permission{true: other, false: d.Default}[i == j]; d.Get(s) != want {
				t.Errorf("--%s changed %s to %s", c.Flag, d.Flag, d.Get(s))
			}
		}
		if c.Set(&s, "always") == nil || c.Set(&s, "") == nil {
			t.Errorf("--%s takes anything", c.Flag)
		}
	}
}

func TestSettingsComeBack(t *testing.T) {
	s := store(t)
	if _, err := s.Load(); !errors.Is(err, ErrNone) {
		t.Errorf("settings that aren't there: %v", err)
	}
	folder := t.TempDir()
	saved, err := s.Change(func(now *Settings) error {
		now.Permissions.Deploy = protocol.Ask
		return now.Tie(protocol.Product{ID: "prod_1", Name: "Shop"}, folder)
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.Load()
	if err != nil || found.Permissions != saved.Permissions || found.Products[0].Folders[0] != folder {
		t.Errorf("%+v, %v", found, err)
	}
	if _, err := s.Change(func(now *Settings) error { now.MostAgents = 0; return nil }); err == nil {
		t.Error("saved settings that don't fit")
	}
	if again, _ := s.Load(); again.MostAgents != 6 {
		t.Error("a change that failed was saved")
	}
}

func TestBrokenSettingsNeverBecomeTheDefaults(t *testing.T) {
	s := store(t)
	if err := private.Folder(s.Folder); err != nil {
		t.Fatal(err)
	}
	for what, text := range map[string]string{
		"not JSON":               `{"version":1`,
		"empty":                  ``,
		"an unknown field":       `{"version":1,"allowAll":true}`,
		"an unknown permission":  `{"version":1,"permissions":{"psuhMain":"never"}}`,
		"an unknown value":       `{"version":1,"permissions":{"commands":"no"}}`,
		"null":                   `{"version":1,"permissions":{"commands":null}}`,
		"asks for each website":  `{"version":1,"permissions":{"internet":"ask"}}`,
		"sandbox none":           `{"version":1,"sandbox":"none"}`,
		"a newer version":        `{"version":2}`,
		"a server without https": `{"version":1,"server":"http://example.com"}`,
		"a folder of nowhere":    `{"version":1,"products":[{"id":"prod_1","name":"Shop","folders":["shop"]}]}`,
		"an address as website":  `{"version":1,"websites":["127.0.0.1"]}`,
		"all websites":           `{"version":1,"websites":["*"]}`,
		"no folder":              `{"version":1,"products":[{"id":"prod_1","name":"Shop","folders":[]}]}`,
	} {
		if err := private.Write(s.File(), []byte(text)); err != nil {
			t.Fatal(err)
		}
		if found, err := s.Load(); err == nil || errors.Is(err, ErrNone) {
			t.Errorf("%s was read as %+v", what, found)
		}
		if _, err := s.Change(func(*Settings) error { return nil }); err == nil {
			t.Errorf("%s was overwritten", what)
		}
	}
	// What an older version didn't know gets its default.
	private.Write(s.File(), []byte(`{"version":1,"permissions":{"commands":"never"}}`))
	if found, err := s.Load(); err != nil || found.Permissions.Commands != protocol.Never || found.Permissions.PushMain != protocol.Never {
		t.Errorf("%+v, %v", found.Permissions, err)
	}
}

func TestWebsites(t *testing.T) {
	s := store(t)
	allowed := s.Allows()
	if allowed("github.com") {
		t.Error("allowed without settings")
	}
	change := func(do func(*Settings, string) (string, error), text, want string) {
		t.Helper()
		if _, err := s.Change(func(now *Settings) error {
			got, err := do(now, text)
			if err == nil && got != want {
				t.Errorf("%q is %q on the list", text, got)
			}
			return err
		}); (err == nil) != (want != "") {
			t.Errorf("%q: %v", text, err)
		}
	}
	change((*Settings).AddWebsite, "https://Docs.Example.com/page", "docs.example.com")
	change((*Settings).AddWebsite, "docs.example.com", "docs.example.com")
	change((*Settings).AddWebsite, "*.example.org", "*.example.org")
	change((*Settings).AddWebsite, "192.168.1.1", "")
	if !allowed("docs.example.com") || !allowed("a.example.org") || !allowed("github.com") || allowed("example.com") {
		t.Error("the list")
	}
	change((*Settings).RemoveWebsite, "docs.example.com", "docs.example.com")
	change((*Settings).RemoveWebsite, "docs.example.com", "")
	if allowed("docs.example.com") {
		t.Error("it is still allowed")
	}
	if slices.Contains(Defaults().Websites, "*.example.org") {
		t.Error("the start list changed")
	}
	private.Write(s.File(), []byte(`{"version":1,"websites":[]}`))
	if found, err := s.Load(); err != nil || len(found.Websites) != 0 || allowed("github.com") {
		t.Error("an empty list isn't empty:", found.Websites, err)
	}
	private.Write(s.File(), []byte(`{`))
	if allowed("github.com") {
		t.Error("allowed with broken settings")
	}
}

func TestServer(t *testing.T) {
	for _, good := range []string{Server, "https://cloudready.example.com:8443", "http://localhost:5285", "http://127.0.0.1:1", "http://[::1]:1"} {
		if err := CheckServer(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"", "cloudready.dev", "http://cloudready.dev", "http://localhost.example.com", "https://a@b.example", "https://a.example/b",
		"https://a.example/", "ftp://a.example", "https://"} {
		if CheckServer(bad) == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestFoldersForAgents(t *testing.T) {
	s := store(t)
	home, _ := os.UserHomeDir()
	project := filepath.Join(home, "dev", "shop")
	os.MkdirAll(project, 0o700)
	os.MkdirAll(filepath.Join(s.Folder, "in"), 0o700)
	found, err := s.Usable(project)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("~", "dev", "shop"); Show(found) != want {
		t.Errorf("shown as %s", Show(found))
	}
	for _, bad := range []string{home, filepath.Dir(home), filepath.VolumeName(home) + string(filepath.Separator), s.Folder, filepath.Join(s.Folder, "in"), filepath.Join(home, "nowhere")} {
		if got, err := s.Usable(bad); err == nil {
			t.Errorf("%s can be used as %s", bad, got)
		}
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(home, "dev", "link")
		os.Symlink(s.Folder, link)
		if _, err := s.Usable(link); err == nil {
			t.Error("a link to the settings can be used")
		}
	}
}

func TestCredentialAndRemove(t *testing.T) {
	s := store(t)
	if found, err := s.Credential(); found != "" || err != nil {
		t.Errorf("%q, %v", found, err)
	}
	credential := protocol.NewCredential()
	if err := s.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	if found, err := s.Credential(); found != credential || err != nil {
		t.Errorf("%q, %v", found, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(s.credential()); info.Mode().Perm() != 0o600 {
			t.Errorf("the credential has %v", info.Mode())
		}
	}
	if s.LogOut() != nil || s.LogOut() != nil {
		t.Error("logging out twice has to work")
	}
	s.Change(func(*Settings) error { return nil })
	os.WriteFile(filepath.Join(s.Folder, private.Unfinished+"1"), nil, 0o600)
	mine := filepath.Join(s.Folder, "mine")
	os.WriteFile(mine, nil, 0o600)
	if err := s.Remove(); err == nil || !strings.Contains(err.Error(), "settings") {
		t.Errorf("a folder with another file in it: %v", err)
	}
	if all, _ := os.ReadDir(s.Folder); len(all) != 1 {
		t.Errorf("left: %v", all)
	}
	os.Remove(mine)
	if err := s.Remove(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(s.Folder); err == nil {
		t.Error("the folder is still there")
	}
}
