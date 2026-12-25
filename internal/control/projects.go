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

	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// mostProjects is how many products have their project remembered. The one whose project changed longest ago goes first.
const mostProjects = 1000

// project is where the agents of one product worked last.
type project struct {
	Product string `json:"product"`
	Path    string `json:"path"`
	// Before are others where they worked, the last one at the end. They only help to see whose a project is.
	Before []string `json:"before"`
}

// mostBefore is how many of them are kept.
const mostBefore = 50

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
	before := slices.DeleteFunc(p.workedIn(product), func(one string) bool { return one == path })
	p.all = slices.DeleteFunc(p.all, func(one project) bool { return one.Product == product })
	p.all = append(p.all, project{product, path, before[max(0, len(before)-mostBefore):]})
	p.all = p.all[max(0, len(p.all)-mostProjects):]
	return p.save()
}

// workedIn gives all places where the agents of a product worked, the last one at the end.
func (p *projects) workedIn(product string) []string {
	for _, one := range p.all {
		if one.Product == product {
			return append(slices.Clone(one.Before), one.Path)
		}
	}
	return nil
}

// moved writes down where the projects are after some have moved.
func (p *projects) moved(where func(string) string) error {
	for i, one := range p.all {
		p.all[i].Path = where(one.Path)
		for n, path := range one.Before {
			one.Before[n] = where(path)
		}
	}
	return p.save()
}

func (p *projects) save() error {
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
	remembered := c.projects.workedIn(product.ID)
	c.mu.Unlock()
	return startsIn(ctx, c.config, remembered, folder, product, c.log)
}

// startsIn is that for the places where agents of the product worked, the last one at the end.
func startsIn(ctx context.Context, config Config, remembered []string, folder string, product protocol.Product, log func(string, ...any)) string {
	for _, path := range slices.Backward(remembered) { // the last one can have stayed where it was when others moved
		if found, err := within(folder, path); err == nil {
			return found
		}
	}
	want := plain(product.Name)
	if config.Repositories == nil || want == "" {
		return folder
	}
	all, err := config.Repositories(ctx, folder)
	if err != nil {
		log("The repositories in %s couldn't be listed: %v", settings.Show(folder), err)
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

// plain is what counts when a folder is compared with a product: its letters and digits, so that "Status Page" is "status-page".
func plain(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}
