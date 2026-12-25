package settings

import (
	"os"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/private"
)

func TestSetPrompt(t *testing.T) {
	most := strings.Repeat("💻", 4000)
	for typed, want := range map[string]string{
		"":                                     "",
		" \n\t\r\n ":                           "",
		"\r\n \r\nA GPU.\r\n\r\n\tUse it.\r\n": "A GPU.\n\n\tUse it.",
		"one\rtwo":                             "one\ntwo",
		"  - a list\n":                         "  - a list", // the blanks of a line stay
		"\n" + most + "\n\n":                   most,         // counted without the blank lines, and in characters
	} {
		var s Settings
		if err := s.SetPrompt(typed); err != nil || s.Prompt != want {
			t.Errorf("%.40q became %.40q, %v", typed, s.Prompt, err)
		}
	}
	for typed, why := range map[string]string{
		most + "a":            "it has 4,001 characters, and 4,000 is the most",
		"SECRET\nred\x1b[31m": "line 2 has a control character in it (U+001B)",
		"SECRET\x00":          "line 1 has a control character in it (U+0000)",
		"SECRET\u0085":        "line 1 has a control character in it (U+0085)",
		"SECRET \xff":         "it isn’t text in UTF-8",
	} {
		s := Settings{Prompt: "before"}
		if err := s.SetPrompt(typed); err == nil || err.Error() != why || s.Prompt != "before" {
			t.Errorf("%.40q: %v, and it is %q", typed, err, s.Prompt)
		}
	}
}

func TestPromptInTheFile(t *testing.T) {
	s := store(t)
	private.Folder(s.Folder)
	read := func(text string) (Settings, error) {
		t.Helper()
		if err := private.Write(s.File(), []byte(text)); err != nil {
			t.Fatal(err)
		}
		return s.Load()
	}
	for _, older := range []string{`{"version":3}`, `{"version":2}`} {
		if found, err := read(older); err != nil || found.Prompt != "" {
			t.Errorf("%q, %v", found.Prompt, err)
		}
	}
	if found, err := read(`{"version":3,"prompt":"\r\nA GPU.\r\nUse it.\n"}`); err != nil || found.Prompt != "A GPU.\nUse it." {
		t.Errorf("%q, %v", found.Prompt, err)
	}
	// What can't be is wrong as all else is, and stays as it was written. The error is logged, so it doesn't have the text.
	for _, wrong := range []string{`"SECRET` + strings.Repeat("a", 4000) + `"`, `"SECRET\u001b"`, "\"SECRET\nx\"", `"SECRET \ud83d"`, `["SECRET"]`, `"SECRET`, `{"SECRET":"SECRET"}`} {
		text := `{"version":3,"prompt":` + wrong + `}`
		if found, err := read(text); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%.40s: %+v, %v", wrong, found.Prompt, err)
		}
		if _, err := s.Change(func(*Settings) error { return nil }); err == nil {
			t.Errorf("%.40s was overwritten", wrong)
		}
		if now, _ := os.ReadFile(s.File()); string(now) != text {
			t.Errorf("%.40s was changed", wrong)
		}
	}
}
