//go:build linux || windows

package sandbox

import (
	"strings"
	"testing"
)

func TestCrashOfAShell(t *testing.T) {
	for _, c := range []struct {
		shell     string
		code      uint32
		started   uint32
		unstarted bool
		plain     int
		says      string
	}{
		{"bash", 0, 3, false, 0, ""},
		{"bash", 7, 3, false, 7, ""},
		{"bash", 0xc0000005, 3, true, 139, "didn't run"},
		{"sh", 0xc0000142, 2, true, 139, "didn't run"},
		{"bash", 0xc0000005, 4, false, 139, "in part"}, // It had started something
		{"pwsh", 0xc0000005, 2, false, 139, "in part"},
		{"git", 0xc0000409, 2, false, 139, "in part"},
		{"bash", 11 << 8, 3, false, 139, ""},  // kill -SEGV $$
		{"bash", 127 << 8, 4, false, 127, ""}, // Another crash of a program that it became
		{"pwsh", 256, 2, false, 1, ""},
		{"pwsh", 1000, 2, false, 1000, ""},
	} {
		unstarted := neverStarted(c.shell, c.code, c.started)
		if unstarted != c.unstarted {
			t.Errorf("%s %#x with %d programs: never started is %v", c.shell, c.code, c.started, unstarted)
		}
		if got := plain(c.shell, c.code); got != c.plain {
			t.Errorf("%s %#x gives %d", c.shell, c.code, got)
		}
		if got := crashed(c.shell, c.code, unstarted); got == "" != (c.says == "") || !strings.Contains(got, c.says) {
			t.Errorf("%s %#x says %q", c.shell, c.code, got)
		}
	}
}
