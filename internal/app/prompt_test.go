package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestPrompt(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	home, _ := filepath.EvalSymlinks(filepath.Dir(r.Folder)) // on macOS and Windows, temporary folders have another name too
	shop := filepath.Join(home, "shop")
	const told = "Outpost tells an agent for Shop in "
	has(t, r.must("prompt"), "YOUR PART", "Nothing yet.", "outpost prompt --edit", "OUTPOST’S PART", told+shop)

	var files []string
	types := func(texts ...string) {
		r.Edit = func(_ context.Context, file string) error {
			files = append(files, file)
			folder, _ := os.Stat(filepath.Dir(file))
			if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && (info.Mode().Perm() != 0o600 || folder.Mode().Perm() != 0o700) {
				t.Errorf("others can read it: %v, %v", info, err)
			}
			text := texts[0]
			texts = texts[1:]
			os.WriteFile(file+"~", []byte(text), 0o600) // some editors leave more than the file
			return os.WriteFile(file, []byte(text), 0o600)
		}
	}
	saved := func() string { s, _ := r.Store.Load(); return s.Prompt }
	gone := func() bool {
		left, _ := filepath.Glob(filepath.Join(r.Store.Folder, "prompt-*"))
		return len(left) == 0
	}

	types("\ufeffIt has an RTX 4090.\r\nUse it.\r\n\r\n")
	has(t, r.must("prompt", "--edit"), "Everyone who can use this Outpost can read it, in every product", "Saved.")
	if saved() != "It has an RTX 4090.\nUse it." || !gone() {
		t.Errorf("%q, %v", saved(), gone())
	}
	if hello := r.server.Connected(1); hello.Prompt != "" {
		t.Errorf("%q", hello.Prompt)
	}
	has(t, r.must("prompt", "--product", "Shop"), "\n\nIt has an RTX 4090.\nUse it.\n\n", told)

	types("It has an RTX 4090.\nUse it.\n")
	has(t, r.must("prompt", "--edit"), "Nothing was changed")

	// Refused, and then edited again
	long := strings.Repeat("é", protocol.MaxPrompt+1)
	r.Terminal = typing("edit\n")
	types(long, "Short")
	r.must("prompt", "--edit")
	if saved() != "Short" || files[len(files)-1] != files[len(files)-2] || !gone() {
		t.Errorf("%q, %q", saved(), files)
	}
	// Refused, and they don't want it
	r.Terminal = typing("discard\n")
	types("a\x1bb")
	if _, err := r.do("prompt", "--edit"); err == nil || saved() != "Short" || !gone() {
		t.Error(err, saved())
	}
	// Refused, and nobody says anything: what was typed isn't lost
	r.Terminal = noTerminal
	types(long)
	_, err := r.do("prompt", "--edit")
	file := files[len(files)-1]
	if text, _ := os.ReadFile(file); err == nil || !strings.Contains(err.Error(), "it has 4,001 characters, and 4,000 is the most. Your text is still in "+settings.Show(file)) || string(text) != long {
		t.Error(err)
	}
	r.Edit = func(context.Context, string) error { return errors.New("exit status 1") }
	if _, err := r.do("prompt", "--edit"); err == nil || saved() != "Short" {
		t.Error(err, saved())
	}
	for _, wrong := range [][]string{{"--product", "Blog"}, {"--edit", "--product", "Shop"}, {"It has an RTX 4090."}} {
		if _, err := r.do(append([]string{"prompt"}, wrong...)...); err == nil {
			t.Errorf("%q isn't refused", wrong)
		}
	}
	log, _ := os.ReadFile(r.Store.Log())
	if has(t, string(log), "Changed the starting prompt"); strings.Contains(string(log), "RTX") || strings.Contains(string(log), "Short") {
		t.Errorf("the text is in the log:\n%s", log)
	}

	// It is of the computer, so it stays with another account, and is said before that
	r.must("logout")
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if asked := r.person.Asked(); saved() != "Short" || !strings.Contains(asked[len(asked)-1].Text, "Your starting prompt stays too, and everyone who can use this Outpost can read it") {
		t.Errorf("%q, %+v", saved(), asked)
	}
	if gone() {
		t.Error("the text that couldn’t be saved is gone")
	}
	if r.must("uninstall"); !gone() {
		t.Error("a draft stays after Outpost is gone")
	}
}

func TestEditor(t *testing.T) {
	has := map[string]string{}
	variable := func(name string) string { return has[name] }
	look := func(name string) (string, error) {
		if name == "nano" || name == "notepad.exe" {
			return "/usr/bin/" + name, nil
		}
		return "", exec.ErrNotFound
	}
	if c, err := editor(t.Context(), "/x", variable, look); err != nil || len(c.Args) != 2 || c.Args[1] != "/x" {
		t.Error(c, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	file := filepath.Join(t.TempDir(), "with 'a' $name; it.txt")
	os.WriteFile(file, nil, 0o600)
	has["EDITOR"], has["VISUAL"] = "false", `sh -c 'printf "%s" "$1" > "$2"' - "two words"`
	c, err := editor(t.Context(), file, variable, look)
	if err != nil {
		t.Fatal(err)
	}
	if said, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	if text, _ := os.ReadFile(file); string(text) != "two words" {
		t.Errorf("%q", text)
	}
}
