package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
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
// refuses what has more in it than a login: the home folder, the settings of Ground Control, the login of the agent itself, and folders of products.
func (s Store) Login(path string, products []Product) (string, error) {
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
	if own := resolved(s.Folder); inside(full, own) || inside(own, full) {
		return "", fmt.Errorf("%s can't be opened, because of the settings of Ground Control", Show(full))
	}
	if inside(full, home) || info.IsDir() && slices.Contains([]string{"/usr", "/etc", "/proc", "/sys", "/dev", "/run", "/tmp", "/var", "/private", resolved(os.TempDir())}, full) {
		return "", fmt.Errorf("%s has more in it than a login. Choose the file or the folder of the login itself", Show(full))
	}
	for _, closed := range []string{".claude", ".claude.json", "Library/Keychains"} {
		if closed = resolved(filepath.Join(home, closed)); inside(full, closed) || inside(closed, full) {
			return "", fmt.Errorf("%s can't be opened, because the login of the agent itself is there", Show(full))
		}
	}
	for _, p := range products {
		for _, folder := range p.Folders {
			if inside(folder, full) {
				return "", fmt.Errorf("%s is in a folder of %s, where agents of %s can read and change it anyway. Keep the login outside of it", Show(full), p.Name, p.Name)
			}
			if inside(full, folder) {
				return "", fmt.Errorf("%s has a folder of %s in it", Show(full), p.Name)
			}
		}
	}
	return full, nil
}

// OpenLogins are those that an agent of this product gets now. One that isn't there any more, or that leads elsewhere since the person agreed to it,
// stays closed, and `closed` hears why. One that programs look for at a link is there twice.
func (s Store) OpenLogins(now Settings, product string, closed func(path string, why error)) (open []string) {
	p, _ := now.Product(product)
	for _, path := range p.Logins {
		found, err := s.Login(path, now.Products)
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

// Found are the usual places of logins that are on this computer and that this product doesn't have yet.
func (s Store) Found(now Settings, product string) (found []LoginPlace) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	p, _ := now.Product(product)
	for _, place := range loginPlaces {
		place.Path = filepath.Join(home, filepath.FromSlash(place.Path))
		full, err := s.Login(place.Path, now.Products)
		if err == nil && !slices.ContainsFunc(p.Logins, func(has string) bool { return inside(has, full) }) {
			found = append(found, place)
		}
	}
	return found
}

// ForGit says whether a login is also one for Git or GitHub.
func ForGit(path string) bool {
	home, err := os.UserHomeDir()
	return err == nil && slices.ContainsFunc(gitLogins, func(one string) bool {
		one = resolved(filepath.Join(home, filepath.FromSlash(one)))
		return inside(one, path) || inside(path, one)
	})
}

// AddLogin opens one for a product, as Login gave it. What was open inside of it is part of it then.
func (s *Settings) AddLogin(product, path string) error {
	p, err := s.product(product)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(p.Logins, func(has string) bool { return inside(has, path) }) {
		return nil
	}
	p.Logins = slices.DeleteFunc(p.Logins, func(has string) bool { return inside(path, has) })
	if len(p.Logins) >= mostLogins {
		return fmt.Errorf("a product can't have more than %d logins", mostLogins)
	}
	p.Logins = append(p.Logins, path)
	return nil
}

// RemoveLogin closes one, and gives it as it was in the settings. It doesn't have to be there any more.
func (s *Settings) RemoveLogin(product, path string) (string, error) {
	p, err := s.product(product)
	if err != nil {
		return "", err
	}
	full, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	i := slices.Index(p.Logins, full) // first as it is written: the path can be a link by now
	if i < 0 {
		i = slices.Index(p.Logins, resolved(full))
	}
	if i < 0 {
		return "", fmt.Errorf("%s isn't open for %s", Show(full), p.Name)
	}
	full = p.Logins[i]
	p.Logins = slices.Delete(p.Logins, i, i+1)
	return full, nil
}

func (s *Settings) product(id string) (*Product, error) {
	i := slices.IndexFunc(s.Products, func(p Product) bool { return p.ID == id })
	if i < 0 {
		return nil, errors.New("this product has no folder on this computer")
	}
	return &s.Products[i], nil
}

func checkLogins(p Product) error {
	if len(p.Logins) > mostLogins {
		return fmt.Errorf("product %s can't have more than %d logins", p.ID, mostLogins)
	}
	for i, path := range p.Logins {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("the login %q has to be a full path", path)
		}
		for j, other := range p.Logins {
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
