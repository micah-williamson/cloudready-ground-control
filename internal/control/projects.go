package control

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/oknormal/cloudready-ground-control/internal/private"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
)

// mostProjects is how many products have their project remembered. The one whose project changed longest ago goes first.
const mostProjects = 1000

// project is where the agents of one product worked last.
type project struct {
	Product string `json:"product"`
	Path    string `json:"path"`
}

// projects is what is remembered about that, the one that changed last at the end. Agents have a say in it, so it only says where to start: it opens
// nothing, and a path that isn't in the folder of the agents counts for nothing.
type projects struct {
	path string
	all  []project
}

// recallProjects reads the file. A broken one is thrown away.
func recallProjects(path string) (*projects, error) {
	p := &projects{path: path}
	data, err := private.Read(path, 8<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &p.all)
	}
	if err != nil {
		p.all = nil
		os.Remove(path)
	}
	return p, err
}

// of gives the project of a product, or nothing.
func (p *projects) of(product string) string {
	for _, one := range p.all {
		if one.Product == product {
			return one.Path
		}
	}
	return ""
}

// set remembers it.
func (p *projects) set(product, path string) error {
	if p.of(product) == path {
		return nil
	}
	p.all = slices.DeleteFunc(p.all, func(one project) bool { return one.Product == product })
	p.all = append(p.all, project{product, path})
	p.all = p.all[max(0, len(p.all)-mostProjects):]
	data, err := json.Marshal(p.all)
	if err != nil {
		return err
	}
	return private.Write(p.path, data)
}

// within gives a folder that is in the folder of the agents, or that folder itself, without links. It refuses all others.
func within(folder, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%q isn't a full path", path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", settings.Show(real))
	}
	above, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(above, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s isn't in %s", settings.Show(real), settings.Show(folder))
	}
	return real, nil
}

// startsIn says where an agent for a product starts: in the project that was last used for it, else in the only repository with the name of the
// product, else in the folder itself.
func (c *Control) startsIn(ctx context.Context, folder string, product protocol.Product) string {
	c.mu.Lock()
	remembered := c.projects.of(product.ID)
	c.mu.Unlock()
	if found, err := within(folder, remembered); err == nil {
		return found
	}
	want := plain(product.Name)
	if c.config.Repositories == nil || want == "" {
		return folder
	}
	all, err := c.config.Repositories(ctx, folder)
	if err != nil {
		c.log("The repositories in %s couldn't be listed: %v", settings.Show(folder), err)
		return folder
	}
	named := slices.DeleteFunc(slices.Clone(all), func(path string) bool { return plain(filepath.Base(path)) != want })
	if len(named) == 1 {
		if found, err := within(folder, named[0]); err == nil {
			return found
		}
	}
	return folder
}

// plain is what counts when a folder is compared with a product: its letters and digits, so that "Ground Control" is "ground-control".
func plain(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}
