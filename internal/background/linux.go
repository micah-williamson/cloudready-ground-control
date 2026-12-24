//go:build linux

package background

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const service = "cloudready-outpost.service"

func unitFile() (string, error) {
	above, err := os.UserConfigDir()
	return filepath.Join(above, "systemd", "user", service), err
}

func systemctl(arguments ...string) error {
	return do("systemctl", append([]string{"--user"}, arguments...)...)
}

func entryFile() (string, error) {
	above, err := os.UserConfigDir()
	return filepath.Join(above, "autostart", "cloudready-outpost.desktop"), err
}

func install(program string) error {
	file, err := unitFile()
	if err != nil {
		return err
	}
	if err := systemctl("show-environment"); err != nil {
		return withDesktop(program)
	}
	if err := removeEntry(); err != nil { // from a time without systemd. Otherwise both would start it
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	err = os.WriteFile(file, []byte(unit(program, variables())), 0o644)
	if err == nil {
		err = systemctl("daemon-reload")
	}
	if err == nil {
		err = systemctl("enable", service)
	}
	if err == nil {
		systemctl("reset-failed", service) // otherwise it doesn't start after it failed a few times. It is an error when there is nothing to reset
		err = systemctl("restart", service)
	}
	if err != nil {
		return errors.Join(err, removeUnit()) // so that there are never two
	}
	return nil
}

// desktops are those that start what is in the autostart folder, by their names in XDG_CURRENT_DESKTOP. Window managers such as i3 and Sway don't.
var desktops = []string{"GNOME", "KDE", "XFCE", "X-Cinnamon", "Cinnamon", "MATE", "LXQt", "LXDE", "Budgie", "Unity", "Pantheon", "Deepin", "DDE", "UKUI", "COSMIC",
	"Enlightenment"}

func autostarts(current string) bool {
	return slices.ContainsFunc(strings.Split(current, ":"), func(one string) bool {
		return slices.ContainsFunc(desktops, func(known string) bool { return strings.EqualFold(one, known) })
	})
}

// withDesktop is for systems without systemd: the desktop starts it at each login, and it is started now.
func withDesktop(program string) error {
	if !autostarts(os.Getenv("XDG_CURRENT_DESKTOP")) {
		return errors.New("there is no systemd for your account, and no desktop here that starts programs at login")
	}
	file, err := entryFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(entry(program, variables())), 0o644); err != nil {
		return err
	}
	if err := (Detached{}).Install(program); err != nil {
		return errors.Join(err, removeEntry())
	}
	return nil
}

func removeEntry() error {
	file, err := entryFile()
	if err != nil {
		return err
	}
	err = gone(file)
	os.Remove(filepath.Dir(file)) // only goes when it is empty
	return err
}

func remove() error { return errors.Join(removeEntry(), removeUnit()) }

func removeUnit() error {
	file, err := unitFile()
	if err != nil {
		return err
	}
	if _, err := os.Lstat(file); os.IsNotExist(err) {
		return nil
	}
	systemctl("disable", "--now", service) // without systemd, taking the files away is all there is to do
	wants := filepath.Join(filepath.Dir(file), "default.target.wants")
	err = errors.Join(gone(filepath.Join(wants, service)), gone(file))
	for _, folder := range []string{wants, filepath.Dir(file), filepath.Dir(filepath.Dir(file))} {
		os.Remove(folder) // only goes when it is empty, and systemd makes it again
	}
	systemctl("daemon-reload")
	systemctl("reset-failed", service)
	return err
}
