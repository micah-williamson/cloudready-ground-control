// Package background starts Ground Control so that it goes on without a terminal, and later again at each login.
package background

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Service is how Ground Control runs on this computer.
type Service interface {
	// Install makes it run now and after each login. ErrOnlyNow says that it runs, but won't start at the next login.
	Install(program string) error
	// Remove takes away all that Install made. It is fine when there is nothing. The program has ended before.
	Remove() error
}

// ErrOnlyNow says that Ground Control was started, and that nothing starts it at the next login.
var ErrOnlyNow = errors.New("it won't start by itself at the next login")

// AtLogin uses what the system has for that: a user service of systemd or the autostart of the desktop, a LaunchAgent, or a scheduled task. Where it
// can't, Ground Control is only started now.
type AtLogin struct{}

func (AtLogin) Install(program string) error {
	why := install(program)
	if why == nil {
		return nil
	}
	if err := (Detached{}).Install(program); err != nil {
		return errors.Join(err, why)
	}
	return fmt.Errorf("%w: %w", ErrOnlyNow, why)
}

func (AtLogin) Remove() error { return remove() }

// variables are what the program needs from here. At a login there is a short PATH, and agents need programs such as node and git from the one that
// the person has in a terminal.
func variables() []variable {
	var all []variable
	for _, name := range []string{"PATH", "GROUND_CONTROL_HOME"} {
		if value := os.Getenv(name); value != "" {
			all = append(all, variable{name, value})
		}
	}
	return all
}

// do runs a program of the system, and says what it said when it fails.
func do(program string, arguments ...string) error {
	said, err := exec.Command(program, arguments...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w. %s", program, strings.Join(arguments, " "), err, strings.TrimSpace(string(said)))
	}
	return nil
}

func gone(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Detached only starts it now, as a program of its own. After a restart of the computer, the person has to run "ground-control start".
type Detached struct{}

func (Detached) Install(program string) error {
	command := exec.Command(program, "run")
	command.Dir = os.TempDir() // so that it doesn't keep the folder of a project in use
	command.SysProcAttr = apart()
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

func (Detached) Remove() error { return nil }
