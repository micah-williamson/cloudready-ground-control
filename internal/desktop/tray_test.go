//go:build !darwin || cgo

package desktop

import "testing"

// Names of the site can have any character, and each system has a mark of its own for the key of an entry.
func TestLabel(t *testing.T) {
	const name = "R&D __init__ & 100% 'new'"
	for system, want := range map[string]string{
		"linux":   "R&D ____init____ & 100% 'new'",
		"windows": "R&&D __init__ && 100% 'new'",
		"darwin":  name,
	} {
		if got := label(system, name); got != want {
			t.Errorf("%s: %q, not %q", system, got, want)
		}
	}
}
