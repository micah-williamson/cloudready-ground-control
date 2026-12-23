package settings

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-ground-control/internal/private"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
)

func store(t *testing.T) Store {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return Store{filepath.Join(home, "settings")}
}

func TestDefaultsAreThoseOfTheSpec(t *testing.T) {
	want := protocol.Permissions{NewChat: "allow", Edit: "allow", Commands: "allow", Internet: "allow", Commit: "allow", PullRequest: "allow",
		PushMain: "ask", Deploy: "ask"}
	if s := Defaults(); s.Permissions != want || s.Sandbox != protocol.SandboxOn || s.MostAgents != 6 || s.BrowserLocalhost != OwnPorts || s.BrowserInternet != protocol.Ask {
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
		now.Folder = folder
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.Load()
	if err != nil || found.Permissions != saved.Permissions || found.Folder != folder || found.Version != 2 {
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
		"not JSON":               `{"version":2`,
		"empty":                  ``,
		"an unknown field":       `{"version":2,"allowAll":true}`,
		"one in the old format":  `{"version":1,"allowAll":true}`,
		"products in the new":    `{"version":2,"products":[]}`,
		"a folder that is null":  `{"version":2,"folder":null,"logins":null,"sandbox":null}`,
		"an unknown permission":  `{"version":1,"permissions":{"psuhMain":"never"}}`,
		"an unknown value":       `{"version":1,"permissions":{"commands":"no"}}`,
		"null":                   `{"version":1,"permissions":{"commands":null}}`,
		"asks for each website":  `{"version":1,"permissions":{"internet":"ask"}}`,
		"sandbox none":           `{"version":1,"sandbox":"none"}`,
		"a newer version":        `{"version":3}`,
		"a server without https": `{"version":1,"server":"http://example.com"}`,
		"a folder of nowhere":    `{"version":2,"folder":"shop"}`,
		"an old folder nowhere":  `{"version":1,"products":[{"id":"prod_1","name":"Shop","folders":["shop"]}]}`,
		"an address as website":  `{"version":2,"websites":["127.0.0.1"]}`,
		"all websites":           `{"version":1,"websites":["*"]}`,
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
	private.Write(s.File(), []byte(`{"version":2,"permissions":{"commands":"never"}}`))
	if found, err := s.Load(); err != nil || found.Permissions.Commands != protocol.Never || found.Permissions.PushMain != protocol.Ask {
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
	private.Write(s.File(), []byte(`{"version":2,"websites":[]}`))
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

func TestOldSettingsAreConverted(t *testing.T) {
	s := store(t)
	if err := private.Folder(s.Folder); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	q := func(path string) string { // as the old Ground Control wrote it, so with \ on Windows
		text, _ := json.Marshal(filepath.Join(home, path))
		return string(text)
	}
	shop := func(folders, logins string) string {
		return `{"id":"prod_1","name":"Shop","folders":[` + folders + `]` + logins + `}`
	}
	blog := `{"id":"prod_2","name":"Blog","folders":[` + q("blog") + `],"logins":[` + q(".npmrc") + `]}`
	for what, one := range map[string]struct {
		products, folder string
		logins           []string
	}{
		"one product with one folder": {shop(q("shop"), `,"logins":[`+q(".aws")+`]`), "shop", []string{".aws"}},
		"one without logins":          {shop(q("shop"), ""), "shop", nil},
		"one with two folders":        {shop(q("shop")+","+q("app"), `,"logins":[`+q(".aws")+`]`), "", nil},
		"two products":                {shop(q("shop"), `,"logins":[`+q(".aws")+`]`) + "," + blog, "", nil},
		"no product":                  {"", "", nil},
	} {
		text := `{"version":1,"account":"sam@example.com","permissions":{"deploy":"never"},"mostAgents":3,"products":[` + one.products + `]}`
		if err := private.Write(s.File(), []byte(text)); err != nil {
			t.Fatal(err)
		}
		found, err := s.Load()
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		folder, logins := "", []string{}
		if one.folder != "" {
			folder = filepath.Join(home, one.folder)
		}
		for _, l := range one.logins {
			logins = append(logins, filepath.Join(home, l))
		}
		if found.Version != 2 || found.Folder != folder || !slices.Equal(found.Logins, logins) ||
			found.Account != "sam@example.com" || found.Permissions.Deploy != protocol.Never || found.Permissions.Commands != protocol.Allow || found.MostAgents != 3 {
			t.Errorf("%s: %+v", what, found)
		}
		// The next change writes the new form
		if _, err := s.Change(func(*Settings) error { return nil }); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if data, _ := os.ReadFile(s.File()); strings.Contains(string(data), "products") || !strings.Contains(string(data), `"version": 2`) {
			t.Errorf("%s: written as %s", what, data)
		}
	}
}

func TestFoldersForAgents(t *testing.T) {
	s := store(t)
	home, _ := os.UserHomeDir()
	dev := filepath.Join(home, "dev")
	for _, folder := range []string{"dev/shop", ".ssh", ".config/app", ".local/bin", "Library/x", "AppData/y", "dev/.hidden", "tools/bin"} {
		os.MkdirAll(filepath.Join(home, filepath.FromSlash(folder)), 0o700)
	}
	os.MkdirAll(filepath.Join(s.Folder, "in"), 0o700)
	// Many projects in one folder, also one that is hidden in it
	for _, good := range []string{dev, filepath.Join(dev, "shop"), filepath.Join(dev, ".hidden"), filepath.Join(home, "tools")} {
		if _, err := s.Usable(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	found, _ := s.Usable(dev)
	if want := filepath.Join("~", "dev"); Show(found) != want {
		t.Errorf("shown as %s", Show(found))
	}
	bad := []string{home, filepath.Dir(home), filepath.VolumeName(home) + string(filepath.Separator), s.Folder, filepath.Join(s.Folder, "in"),
		filepath.Join(home, "nowhere")}
	for _, one := range []string{".ssh", ".config", ".config/app", ".local/bin", "Library", "Library/x", "AppData", "AppData/y"} {
		bad = append(bad, filepath.Join(home, filepath.FromSlash(one)))
	}
	if runtime.GOOS == "windows" {
		bad = append(bad, os.Getenv("SystemRoot"), filepath.Join(os.Getenv("SystemRoot"), "System32"), os.Getenv("ProgramFiles"), os.Getenv("SystemDrive")+`\Users`)
	} else {
		bad = append(bad, "/usr", "/usr/share", "/etc", "/var", "/tmp", "/opt", "/bin", "/proc", "/dev")
	}
	for _, one := range bad {
		if _, err := os.Stat(one); err != nil && !strings.HasPrefix(one, home) {
			continue
		}
		if got, err := s.Usable(one); err == nil {
			t.Errorf("%s can be used as %s", one, got)
		}
	}

	// Programs that run outside of the sandbox
	program := filepath.Join(dev, "shop", "claude")
	outside := filepath.Join(home, "tools", "bin", "claude")
	os.WriteFile(program, nil, 0o700)
	os.WriteFile(outside, nil, 0o700)
	for what, one := range map[string]string{"in the folder": program, "deep in it": filepath.Join(dev, "shop", "not-there-yet")} {
		if got, err := s.Usable(dev, "", one); err == nil || !strings.Contains(err.Error(), "outside of the sandbox") {
			t.Errorf("a program %s: %s, %v", what, got, err)
		}
	}
	if _, err := s.Usable(dev, outside); err != nil {
		t.Error("a program outside of the folder:", err)
	}

	if runtime.GOOS == "windows" {
		return // links need a permission there
	}
	for name, to := range map[string]string{"to-settings": s.Folder, "to-home": home, "to-ssh": filepath.Join(home, ".ssh"), "to-system": "/usr/share"} {
		link := filepath.Join(dev, name)
		os.Symlink(to, link)
		if got, err := s.Usable(link); err == nil {
			t.Errorf("%s can be used: %s", name, got)
		}
	}
	// A link in the folder to a program outside of it, which an agent could point elsewhere, and a link outside to a program in it
	os.Symlink(outside, filepath.Join(dev, "claude-link"))
	if _, err := s.Usable(dev, filepath.Join(dev, "claude-link")); err == nil {
		t.Error("a link to a program is in the folder")
	}
	os.Symlink(program, filepath.Join(home, "tools", "bin", "linked"))
	if _, err := s.Usable(dev, filepath.Join(home, "tools", "bin", "linked")); err == nil {
		t.Error("a program in the folder is behind a link")
	}
	// The home folder by another way
	way := filepath.Join(filepath.Dir(s.Folder), "way")
	os.Symlink(home, way)
	t.Setenv("HOME", way)
	if got, err := s.Usable(home); err == nil {
		t.Error("the home folder can be used:", got)
	}
	if got, err := s.Usable(filepath.Join(home, ".ssh")); err == nil {
		t.Error("a folder of settings can be used:", got)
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
