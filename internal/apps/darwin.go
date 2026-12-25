//go:build darwin

package apps

import (
	"errors"
	"os"
	"path/filepath"
)

const icon = "Contents/Resources/icon.icns"

// bundle is in the folder of the person for apps, which Spotlight and the Finder know.
func bundle() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Applications", Name+".app"), err
}

// Icon gives the file with the icon, once Add made it. On a Mac it is in the app.
func Icon(string) string {
	app, _ := bundle()
	return filepath.Join(app, icon)
}

func (o OfPerson) Add(program string) error {
	app, err := bundle()
	if err != nil {
		return err
	}
	inside := filepath.Join(app, "Contents")
	return errors.Join(
		keep(filepath.Join(app, icon), icns(o.Icon), 0o644),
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
