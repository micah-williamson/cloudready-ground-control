//go:build darwin

package background

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const label = "dev.cloudready.ground-control"

func agentFile() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), err
}

// session is the one of the person at the screen.
func session() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func install(program string) error {
	file, err := agentFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	do("launchctl", "bootout", session()+"/"+label) // the one before. It is an error when there is none
	if err := os.WriteFile(file, []byte(agent(label, program, variables())), 0o644); err != nil {
		return err
	}
	for range 10 { // the one before can still be on its way out
		if err = do("launchctl", "bootstrap", session(), file); err == nil {
			return nil
		}
		time.Sleep(time.Second / 2)
	}
	return errors.Join(err, remove()) // so that there are never two
}

func remove() error {
	file, err := agentFile()
	if err != nil {
		return err
	}
	do("launchctl", "bootout", session()+"/"+label)
	return gone(file)
}
