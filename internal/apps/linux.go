//go:build linux

package apps

import (
	"errors"
	"os"
	"path/filepath"
)

func entryFile() (string, error) {
	above := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(above) { // as the specification says
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		above = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(above, "applications", ID+".desktop"), nil
}

// Icon gives the file with the icon, once Add made it. folder is that of Outpost.
func Icon(folder string) string { return filepath.Join(folder, "icon.png") }

func (o OfPerson) icon() string { return Icon(o.Folder) }

func (o OfPerson) Add(program string) error {
	file, err := entryFile()
	if err != nil {
		return err
	}
	if err := keep(o.icon(), o.Icon(256), 0o644); err != nil {
		return err
	}
	return keep(file, []byte(entry(program, o.icon())), 0o644)
}

func (o OfPerson) Remove() error {
	file, err := entryFile()
	if err != nil {
		return err
	}
	return errors.Join(gone(file), gone(o.icon()))
}
