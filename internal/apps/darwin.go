//go:build darwin

package apps

import (
	"errors"
	"os"
	"path/filepath"
)

// bundle is in the folder of the person for apps, which Spotlight and the Finder know.
func bundle() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Applications", Name+".app"), err
}

func (o OfPerson) Add(program string) error {
	app, err := bundle()
	if err != nil {
		return err
	}
	inside := filepath.Join(app, "Contents")
	return errors.Join(
		keep(filepath.Join(inside, "Resources", "icon.icns"), icns(o.Icon), 0o644),
		keep(filepath.Join(inside, "MacOS", "open"), []byte(opener(program)), 0o755),
		keep(filepath.Join(inside, "Info.plist"), []byte(info), 0o644), // the last one, so that it is an app only when all of it is there
	)
}

func (OfPerson) Remove() error {
	app, err := bundle()
	if err != nil {
		return err
	}
	return os.RemoveAll(app)
}
