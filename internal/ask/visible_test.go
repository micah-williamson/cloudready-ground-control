package ask

import (
	"strings"
	"testing"
)

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"make":                               "> make",
		"a &&\n  b":                          "> a &&\n>   b",
		"a\r\nb\rc":                          "> a\n> b[U+000D]c",
		"echo \u202edangerous\u2066":         "> echo [U+202E]dangerous[U+2066]",
		"a\u200bb\u00a0c\u3164d\te\u2028f":   "> a[U+200B]b[U+00A0]c[U+3164]d[U+0009]e[U+2028]f",
		"npm run deploy -- --name \"Größe\"": "> npm run deploy -- --name \"Größe\"",
		"make\nAllowed by Sam":               "> make\n> Allowed by Sam",
		"\x1b[2Jmake":                        "> [U+001B][2Jmake",
	} {
		if got := Visible(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
	if !Fits(Visible("npm run deploy")) || Fits(Visible(strings.Repeat("a", 401))) || Fits(Visible(strings.Repeat("a\n", 8))) {
		t.Error("what fits")
	}
}
