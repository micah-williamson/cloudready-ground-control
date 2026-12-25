//go:build !linux && !darwin && !windows

package apps

func (OfPerson) Add(string) error { return nil }
func (OfPerson) Remove() error    { return nil }
