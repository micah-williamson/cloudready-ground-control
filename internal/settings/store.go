package settings

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/micah-williamson/cloudready-ground-control/internal/filter"
	"github.com/micah-williamson/cloudready-ground-control/internal/journal"
	"github.com/micah-williamson/cloudready-ground-control/internal/private"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

const largest = 1 << 20

// Store is the folder of Ground Control. Agents must not get at anything in it.
type Store struct{ Folder string }

// ErrNone says that nothing was set up yet.
var ErrNone = errors.New("Ground Control isn't set up on this computer")

// Place is where the files are: ~/.config/ground-control on Linux, ~/Library/Application Support/ground-control on a Mac, and
// %LocalAppData%\ground-control on Windows, where the other folder for settings can be copied to other computers. GROUND_CONTROL_HOME is another one.
func Place() (Store, error) {
	if own := os.Getenv("GROUND_CONTROL_HOME"); own != "" {
		if !filepath.IsAbs(own) {
			return Store{}, errors.New("GROUND_CONTROL_HOME has to be a full path")
		}
		return Store{filepath.Clean(own)}, nil
	}
	find := os.UserConfigDir
	if runtime.GOOS == "windows" {
		find = os.UserCacheDir // is %LocalAppData% itself
	}
	above, err := find()
	if err != nil {
		return Store{}, err
	}
	return Store{filepath.Join(above, "ground-control")}, nil
}

func (s Store) path(name string) string { return filepath.Join(s.Folder, name) }

func (s Store) File() string    { return s.path("settings.json") }
func (s Store) Log() string     { return s.path("log") }
func (s Store) Socket() string  { return s.path("socket") }
func (s Store) Starts() string  { return s.path("starts.json") }
func (s Store) Running() string { return s.path("running.lock") }

// Agents has a folder for each agent that runs now.
func (s Store) Agents() string { return s.path("agents") }

func (s Store) credential() string { return s.path("credential") }
func (s Store) lock() string       { return s.path("settings.lock") }

// Load reads the settings. ErrNone says that there are none. A file that is broken is an error, and never becomes the defaults: those can allow more
// than the person did. Only what is missing in it gets its default, because an older Ground Control didn't know it.
func (s Store) Load() (Settings, error) {
	data, err := private.Read(s.File(), largest)
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, ErrNone
	}
	if err != nil {
		return Settings{}, err
	}
	found := Defaults()
	err = json.Unmarshal(data, &found, json.RejectUnknownMembers(true))
	if err == nil {
		err = found.check()
	}
	if err != nil {
		return Settings{}, fmt.Errorf("the settings in %s are broken: %w", s.File(), err)
	}
	return found, nil
}

// Allows is for filter.ForAgent. It reads the list each time, so a website that the person adds or removes counts at once, also for agents that run.
// When the settings are broken, no website is allowed.
func (s Store) Allows() func(website string) bool {
	return func(website string) bool {
		now, err := s.Load()
		return err == nil && filter.On(now.Websites, website)
	}
}

// Change reads the settings, changes them and writes them, while no other command can. When there are none yet, it starts with the defaults.
func (s Store) Change(change func(*Settings) error) (Settings, error) {
	if err := private.Folder(s.Folder); err != nil {
		return Settings{}, err
	}
	unlock, err := private.Lock(s.lock())
	if err != nil {
		return Settings{}, err
	}
	defer unlock()
	now, err := s.Load()
	if errors.Is(err, ErrNone) {
		now, err = Defaults(), nil
	}
	if err == nil {
		err = change(&now)
	}
	if err == nil {
		err = now.check()
	}
	if err != nil {
		return Settings{}, err
	}
	data, err := json.Marshal(now, jsontext.WithIndent("  "))
	if err != nil {
		return Settings{}, err
	}
	return now, private.Write(s.File(), append(data, '\n'))
}

// Credential is what this computer proves with that it is itself. It is empty when nobody is logged in.
func (s Store) Credential() (string, error) {
	sealed, err := private.Read(s.credential(), largest)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	secret, err := private.Unseal(sealed)
	if err != nil {
		return "", fmt.Errorf("the credential can't be read: %w", err)
	}
	return strings.TrimSpace(string(secret)), nil
}

// LogIn keeps the credential.
func (s Store) LogIn(credential string) error {
	if err := private.Folder(s.Folder); err != nil {
		return err
	}
	sealed, err := private.Seal([]byte(credential))
	if err != nil {
		return err
	}
	return private.Write(s.credential(), sealed)
}

// LogOut deletes the credential. Folders and permissions stay.
func (s Store) LogOut() error { return remove(s.credential()) }

func remove(path string) error {
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Remove deletes all files of Ground Control, and its folder. It only takes away what it knows, so a file of someone else is never lost.
func (s Store) Remove() error {
	names := []string{s.File(), s.credential(), s.Starts(), s.Log(), journal.Before(s.Log()), s.Socket(), s.Running(), s.lock(), s.Agents()}
	unfinished, _ := filepath.Glob(s.path(private.Unfinished + "*"))
	var failed []error
	for _, name := range append(append(names, unfinished...), s.Folder) {
		failed = append(failed, remove(name))
	}
	return errors.Join(failed...)
}

// Usable gives the full path of a folder that agents may work in, without links in it. It refuses those that have too much in them: the home folder,
// and any that the settings of Ground Control are in.
func (s Store) Usable(folder string) (string, error) {
	full, err := filepath.Abs(folder)
	if err == nil {
		full, err = filepath.EvalSymlinks(full)
	}
	if err != nil {
		return "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", full)
	}
	own := resolved(s.Folder)
	if home, err := os.UserHomeDir(); inside(full, own) || err == nil && inside(full, resolved(home)) {
		return "", fmt.Errorf("%s has more in it than one project. Go to the folder of the project first", Show(full))
	}
	if inside(own, full) {
		return "", errors.New("agents can't work in the folder of Ground Control itself")
	}
	return full, nil
}

// resolved follows the links in a path, as far as it is there.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	if above := filepath.Dir(path); above != path {
		return filepath.Join(resolved(above), filepath.Base(path))
	}
	return path
}

// inside says whether path is the folder or something in it.
func inside(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Show writes a path as people see it, with ~ for the home folder, and so that it fits in a message.
func Show(path string) string {
	if home, err := os.UserHomeDir(); err == nil {
		for _, home := range []string{home, resolved(home)} {
			if inside(home, path) {
				rel, _ := filepath.Rel(home, path)
				path = filepath.Join("~", rel)
				break
			}
		}
	}
	return protocol.Line(path, 400)
}
