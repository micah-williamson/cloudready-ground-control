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
	"slices"
	"strings"

	"github.com/oknormal/cloudready-ground-control/internal/filter"
	"github.com/oknormal/cloudready-ground-control/internal/journal"
	"github.com/oknormal/cloudready-ground-control/internal/private"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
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

// Projects is where it is kept in which project the agents of each product worked last. Agents have a say in that, so it isn't in the settings.
func (s Store) Projects() string { return s.path("projects.json") }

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
	var written struct {
		Version int `json:"version"`
	}
	err = json.Unmarshal(data, &written)
	if err == nil && written.Version == 1 {
		err = fromVersion1(data, &found)
	} else if err == nil {
		err = json.Unmarshal(data, &found, json.RejectUnknownMembers(true))
	}
	if err == nil {
		err = found.check()
	}
	if err != nil {
		return Settings{}, fmt.Errorf("the settings in %s are broken: %w", s.File(), err)
	}
	return found, nil
}

// fromVersion1 reads settings from before 0.2, which had folders and logins by product. The one folder of one product stays, with its logins. With
// more than that there is no folder until the person chose one, so that no agent ever gets more than they said yes to.
func fromVersion1(data []byte, into *Settings) error {
	old := struct {
		Settings
		Products []struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Folders []string `json:"folders"`
			Logins  []string `json:"logins"`
		} `json:"products"`
	}{Settings: *into}
	if err := json.Unmarshal(data, &old, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	*into = old.Settings
	into.Version, into.Folder, into.Logins = version, "", []string{}
	if len(old.Products) == 1 && len(old.Products[0].Folders) == 1 {
		into.Folder = old.Products[0].Folders[0]
		into.Logins = append(into.Logins, old.Products[0].Logins...)
	}
	return nil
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

// LogOut deletes the credential. The folder and the permissions stay.
func (s Store) LogOut() error { return remove(s.credential()) }

func remove(path string) error {
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Remove deletes all files of Ground Control, and its folder. It only takes away what it knows, so a file of someone else is never lost.
func (s Store) Remove() error {
	names := []string{s.File(), s.credential(), s.Starts(), s.Projects(), s.Log(), journal.Before(s.Log()), s.Socket(), s.Running(), s.lock(), s.Agents()}
	unfinished, _ := filepath.Glob(s.path(private.Unfinished + "*"))
	var failed []error
	for _, name := range append(append(names, unfinished...), s.Folder) {
		failed = append(failed, remove(name))
	}
	return errors.Join(failed...)
}

// Usable gives the full path of a folder that agents may work in, without links in it. It can have many projects in it, but not the home folder with its
// logins and settings, not a system folder, and nothing that Ground Control or one of the programs is in: those run outside of the sandbox, so an
// agent must not be able to replace them.
func (s Store) Usable(folder string, programs ...string) (string, error) {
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
		return "", fmt.Errorf("%s isn't a folder", Show(full))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	const instead = "Choose a folder for your projects, such as ~/dev"
	if filepath.Dir(full) == full || holds(full, home) {
		return "", fmt.Errorf("%s has your logins and settings in it. %s", Show(full), instead)
	}
	if holds(s.Folder, full) || holds(full, s.Folder) {
		return "", fmt.Errorf("%s can't be used, because the settings of Ground Control are there. %s", Show(full), instead)
	}
	if name, private := privateFolder(home, full); private {
		return "", fmt.Errorf("%s is in %s, where programs keep logins and settings. %s", Show(full), name, instead)
	}
	if systemFolder(full) {
		return "", fmt.Errorf("%s is a folder of the system. %s", Show(full), instead)
	}
	for _, program := range programs {
		if program != "" && (holds(full, program) || holds(full, resolved(program))) {
			return "", fmt.Errorf("%s has the program %s in it, which runs outside of the sandbox, so an agent could replace it. Move the program, or choose another folder",
				Show(full), Show(program))
		}
	}
	return full, nil
}

// holds says whether path is the folder or something in it. It compares the files themselves, so that other upper and lower case, or another way to
// the same place, makes no difference.
func holds(folder, path string) bool {
	if inside(resolved(folder), resolved(path)) {
		return true
	}
	it, err := os.Stat(folder)
	if err != nil {
		return false
	}
	for {
		if other, err := os.Stat(path); err == nil && os.SameFile(it, other) {
			return true
		}
		above := filepath.Dir(path)
		if above == path {
			return false
		}
		path = above
	}
}

// privateFolder gives the folder right below the home folder that a path is in, when it is one of those for settings.
func privateFolder(home, path string) (string, bool) {
	it, err := os.Stat(home)
	if err != nil {
		return "", false
	}
	for above := filepath.Dir(path); above != path; path, above = above, filepath.Dir(above) {
		if other, err := os.Stat(above); err != nil || !os.SameFile(it, other) {
			continue
		}
		name := filepath.Base(path)
		same := func(a, b string) bool { return a == b }
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			same = strings.EqualFold
		}
		return "~" + string(filepath.Separator) + name, strings.HasPrefix(name, ".") || same(name, "Library") || same(name, "AppData")
	}
	return "", false
}

// systemFolder says whether the system keeps its own files there.
func systemFolder(path string) bool {
	// Nothing in these, and these themselves but not all that is in them
	whole := []string{"/usr", "/etc", "/private/etc", "/proc", "/sys", "/dev", "/boot", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/nix", "/snap",
		"/System", "/Library", "/Applications"}
	itself := []string{"/var", "/private", "/private/var", "/tmp", "/private/tmp", "/run", "/opt", "/srv", "/mnt", "/media", "/home", "/root", "/Users",
		"/Volumes"}
	if runtime.GOOS == "windows" {
		whole, itself = nil, []string{os.Getenv("SystemDrive") + `\Users`}
		for _, variable := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
			if folder := os.Getenv(variable); folder != "" {
				whole = append(whole, folder)
			}
		}
	}
	info, err := os.Stat(path)
	return slices.ContainsFunc(whole, func(folder string) bool { return holds(folder, path) }) ||
		err == nil && slices.ContainsFunc(itself, func(folder string) bool {
			other, failed := os.Stat(folder)
			return failed == nil && os.SameFile(info, other)
		})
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
