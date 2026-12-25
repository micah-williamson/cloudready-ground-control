package settings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

const mostLogins = 20

// LoginPlace is where a program keeps its login.
type LoginPlace struct {
	Path string // below the home folder
	Of   string // such as "AWS"
}

// loginPlaces are offered when they are there. Logins for Git aren't among them: with those, a script could push to main.
var loginPlaces = []LoginPlace{
	{".aws", "AWS"},
	{".config/gcloud", "Google Cloud"},
	{".azure", "Azure"},
	{".kube/config", "Kubernetes"},
	{".docker/config.json", "Docker"},
	{".npmrc", "npm"},
	{".terraform.d/credentials.tfrc.json", "Terraform"},
	{".pulumi/credentials.json", "Pulumi"},
	{".config/.wrangler", "Cloudflare"},
	{".wrangler", "Cloudflare"},
	{".fly/config.yml", "Fly.io"},
	{".config/netlify/config.json", "Netlify"},
	{".local/share/com.vercel.cli", "Vercel"},
	{"Library/Application Support/com.vercel.cli", "Vercel"},
	{".config/configstore/firebase-tools.json", "Firebase"},
}

// gitLogins can push to main or change the account, whatever the permissions say.
var gitLogins = []string{".ssh", ".config/gh", ".git-credentials", ".config/git/credentials", ".netrc"}

// NeedsLogins says whether deploying takes logins that the person opened. Without the sandbox nothing is closed, so there is nothing to open.
func (s Settings) NeedsLogins() bool {
	return s.Permissions.Deploy != protocol.Never && s.Sandbox == protocol.SandboxOn
}

// Login gives the full path of a login that agents may read for deploying, without links in it. It only looks at where it is, and never opens it. It
// refuses what has more in it than a login: the home folder, the settings of Outpost, the login of the agent itself, and the folders of the
// agents.
func (s Store) Login(path string) (string, error) {
	now, err := s.Load()
	if err != nil && !errors.Is(err, ErrNone) {
		return "", err
	}
	return s.login(path, now.Folders())
}

func (s Store) login(path string, folders []string) (string, error) {
	full, err := filepath.Abs(path)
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
	if !info.IsDir() && !info.Mode().IsRegular() { // such as a socket, which does more than being read
		return "", fmt.Errorf("%s isn't a file or a folder", Show(full))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	home = resolved(home)
	if Linked(home, full) {
		return "", fmt.Errorf("%s is a link that Outpost doesn't follow. Choose where it leads", Show(full))
	}
	if own := resolved(s.Folder); inside(full, own) || inside(own, full) {
		return "", fmt.Errorf("%s can't be opened, because of the settings of Outpost", Show(full))
	}
	if inside(full, home) || info.IsDir() && slices.Contains([]string{"/usr", "/etc", "/proc", "/sys", "/dev", "/run", "/tmp", "/var", "/private", resolved(os.TempDir())}, full) {
		return "", fmt.Errorf("%s has more in it than a login. Choose the file or the folder of the login itself", Show(full))
	}
	for _, closed := range []string{".claude", ".claude.json", "Library/Keychains"} {
		if closed = resolved(filepath.Join(home, closed)); inside(full, closed) || inside(closed, full) {
			return "", fmt.Errorf("%s can't be opened, because the login of the agent itself is there", Show(full))
		}
	}
	for _, agents := range folders {
		if inside(agents, full) {
			return "", fmt.Errorf("%s is in %s, where agents can read and change it anyway. Keep the login outside of it", Show(full), Show(agents))
		}
		if inside(full, agents) {
			return "", fmt.Errorf("%s has the folder of the agents in it", Show(full))
		}
	}
	return full, nil
}

// LoginsIn are the opened logins that are in a folder. Agents that work there can read those, whatever Deploy is set to.
func (s Settings) LoginsIn(folder string) (in []string) {
	for _, path := range s.Logins {
		if inside(folder, path) {
			in = append(in, path)
		}
	}
	return in
}

// OpenLogins are those that an agent gets now. One that isn't there any more, or that leads elsewhere since the person agreed to it, stays closed,
// and `closed` hears why. One that programs look for at a link is there twice.
func (s Store) OpenLogins(now Settings, closed func(path string, why error)) (open []string) {
	for _, path := range now.Logins {
		found, err := s.login(path, now.Folders())
		if err == nil && found != path {
			err = errors.New("it leads somewhere else now")
		}
		if err != nil {
			closed(path, err)
			continue
		}
		open = append(open, path)
	}
	return append(open, linked(open)...)
}

// linked are the usual places of logins that are links to something open, such as ~/.aws to a folder with all settings of the person. Programs only look
// there. Nothing more is open with them.
func linked(open []string) (places []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	for _, place := range loginPlaces {
		below := filepath.FromSlash(place.Path)
		leads, err := filepath.EvalSymlinks(filepath.Join(home, below))
		if err != nil || leads == filepath.Join(resolved(home), below) {
			continue
		}
		for _, path := range open {
			at := filepath.Join(home, below)
			if rel, err := filepath.Rel(leads, path); err == nil && inside(leads, path) {
				at = filepath.Join(at, rel)
			} else if !inside(path, leads) {
				continue
			}
			places = append(places, at)
		}
	}
	return places
}

// LoginNames are all that an agent can ask for by name, such as "AWS". None is for Git.
func LoginNames() (names []string) {
	for _, place := range loginPlaces {
		if !slices.Contains(names, place.Of) {
			names = append(names, place.Of)
		}
	}
	return names
}

// ErrNoLogin says that there is no such login on this computer.
var ErrNoLogin = errors.New("there is no such login on this computer")

// LoginsOf gives the places of a login that an agent asked for by its name, one of LoginNames. The names and the places are only those from above: an
// agent never says a path. When one of them can't be opened, none is. One that programs look for at a link is there twice, as with OpenLogins.
func (s Store) LoginsOf(now Settings, name string) (open []string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	for _, place := range loginPlaces {
		if place.Of != name {
			continue
		}
		full, err := s.login(filepath.Join(home, filepath.FromSlash(place.Path)), now.Folders())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil && ForGit(full) {
			err = fmt.Errorf("%s is also a login for Git", Show(full))
		}
		if err != nil {
			return nil, err
		}
		open = append(open, full)
	}
	if len(open) == 0 {
		return nil, ErrNoLogin
	}
	return append(open, linked(open)...), nil
}

// Found are the usual places of logins that are on this computer and that aren't open yet.
func (s Store) Found(now Settings) (found []LoginPlace) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	for _, place := range loginPlaces {
		place.Path = filepath.Join(home, filepath.FromSlash(place.Path))
		full, err := s.login(place.Path, now.Folders())
		if err == nil && !slices.ContainsFunc(now.Logins, func(has string) bool { return inside(has, full) }) {
			found = append(found, place)
		}
	}
	return found
}

// Kinds are what logins are of, such as "AWS", and never where they are. It is for a question that leaves this computer.
func Kinds(logins []string) []string {
	home, _ := os.UserHomeDir()
	kinds := []string{}
	for _, path := range logins {
		kind := "another login"
		for _, place := range loginPlaces {
			usual := resolved(filepath.Join(home, filepath.FromSlash(place.Path)))
			if at := resolved(path); inside(usual, at) || inside(at, usual) {
				kind = place.Of
				break
			}
		}
		if !slices.Contains(kinds, kind) && len(kinds) < protocol.MaxLogins {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// ForGit says whether a login is also one for Git or GitHub.
func ForGit(path string) bool {
	home, err := os.UserHomeDir()
	return err == nil && slices.ContainsFunc(gitLogins, func(one string) bool {
		one = resolved(filepath.Join(home, filepath.FromSlash(one)))
		return inside(one, path) || inside(path, one)
	})
}

// AddLogin opens one, as Login gave it. What was open inside of it is part of it then.
func (s *Settings) AddLogin(path string) error {
	if slices.ContainsFunc(s.Logins, func(has string) bool { return inside(has, path) }) {
		return nil
	}
	rest := slices.DeleteFunc(slices.Clone(s.Logins), func(has string) bool { return inside(path, has) })
	if len(rest) >= mostLogins {
		return fmt.Errorf("there can't be more than %d logins", mostLogins)
	}
	s.Logins = append(rest, path)
	return nil
}

// RemoveLogin closes one, and gives it as it was in the settings. It doesn't have to be there any more.
func (s *Settings) RemoveLogin(path string) (string, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	i := slices.Index(s.Logins, full) // first as it is written: the path can be a link by now
	if i < 0 {
		i = slices.Index(s.Logins, resolved(full))
	}
	if i < 0 {
		return "", fmt.Errorf("%s isn't open", Show(full))
	}
	full = s.Logins[i]
	s.Logins = slices.Delete(slices.Clone(s.Logins), i, i+1)
	return full, nil
}

func checkLogins(logins []string) error {
	if len(logins) > mostLogins {
		return fmt.Errorf("there can't be more than %d logins", mostLogins)
	}
	for i, path := range logins {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("the login %q has to be a full path", path)
		}
		for j, other := range logins {
			if i != j && inside(other, path) {
				return fmt.Errorf("the login %q is a part of %q", path, other)
			}
		}
	}
	return nil
}

// Typed is the full path of what someone typed in a folder. Not every shell replaces ~.
func Typed(folder, path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/' || runtime.GOOS == "windows" && rest[0] == '\\') {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(folder, path)
	}
	return filepath.Clean(path)
}
