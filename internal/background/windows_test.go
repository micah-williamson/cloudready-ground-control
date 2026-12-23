//go:build windows

package background

// installed says whether something starts Ground Control at the next login.
func installed() bool { return schtasks("/query", "/tn", taskName) == nil }
