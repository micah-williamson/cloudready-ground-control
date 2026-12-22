//go:build linux

package background

import (
	"errors"
	"os"
	"path/filepath"
)

const service = "ground-control.service"

func unitFile() (string, error) {
	above, err := os.UserConfigDir()
	return filepath.Join(above, "systemd", "user", service), err
}

func systemctl(arguments ...string) error {
	return do("systemctl", append([]string{"--user"}, arguments...)...)
}

func install(program string) error {
	file, err := unitFile()
	if err != nil {
		return err
	}
	if err := systemctl("show-environment"); err != nil {
		return errors.New("there is no systemd for your account")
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
		return errors.Join(err, remove()) // so that there are never two
	}
	return nil
}

func remove() error {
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
