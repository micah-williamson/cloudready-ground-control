//go:build !linux && !darwin && !windows

package apps

// Icon is only where there are apps.
func Icon(string) string { return "" }

func (OfPerson) Add(string) error { return nil }
func (OfPerson) Remove() error    { return nil }
