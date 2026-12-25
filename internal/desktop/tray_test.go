//go:build !darwin || cgo

package desktop

import "testing"

// Names of the site can have any character, and each system has a mark of its own for the key of an entry.
func TestLabel(t *testing.T) {
	const name = "R&D __init__ & 100% 'new'"
	for system, want := range map[string]string{
		"linux":   "R&D ____init____ & 100% 'new'",
		"windows": "R&&D __init__ && 100% 'new'",
		"gnome":   "R&D ___init__ & 100% 'new'",
		"darwin":  name,
	} {
		if got := label(system, name); got != want {
			t.Errorf("%s: %q, not %q", system, got, want)
		}
	}
	// What the extension does with it: label.replace(/_([^_])/, '$1')
	for _, name := range []string{"", "_", "__", "a_b", "a_b_c", "__init__", "a__b", "_a", "a_", "git push origin my_new__branch_"} {
		shown := label("gnome", name)
		if at := marked.FindStringIndex(shown); at != nil {
			shown = shown[:at[0]] + shown[at[0]+1:]
		}
		if shown != name {
			t.Errorf("GNOME shows %q as %q", name, shown)
		}
	}
}
