// Package repositories finds the repositories of Git in a folder. It only reads, and starts no git.
//
// What it reads can be from an agent of before. So nothing counts as a part of a repository elsewhere, unless that says so too.
package repositories

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Place is a folder with a .git.
type Place struct {
	Path     string // the folder that has the .git
	Git      string // its Git folder. For a worktree the one in .git/worktrees
	Common   string // the Git folder of the repository. The same as Git when it is no worktree
	Worktree bool
	Broken   error // it can't be used, and why. Git and Common can be empty then
}

// Found is all that is in a folder, at any depth.
type Found struct {
	Folder string
	Places []Place  // by path. Submodules are Places too
	Bare   []string // Git folders without files of a project beside them, by path
}

const (
	most    = 1000
	longest = 15 * time.Second
)

// Find walks through all of a folder. It follows no links, and doesn't go into .git and node_modules.
//
// It gives all that there is or an error, because nobody would notice that something is missing. A broken .git is a Place with Broken.
func Find(ctx context.Context, folder string) (Found, error) {
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return Found{}, err
	}
	late := fmt.Errorf("looking for repositories in %s took longer than %s. Choose a smaller folder", folder, longest)
	ctx, done := context.WithTimeoutCause(ctx, longest, late)
	defer done()
	f := Found{Folder: folder}
	if _, err := os.ReadDir(folder); err != nil {
		return Found{}, err
	}
	var walk func(dir string) error
	walk = func(dir string) error {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		entries, err := List(dir)
		if err != nil {
			return err
		}
		// What is in one is looked at too: a few files that look like a repository must not hide the projects beside them
		if Bare(entries) {
			f.Bare = append(f.Bare, dir)
		}
		if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == ".git" }) {
			p, err := At(dir)
			if err != nil {
				p.Path, p.Broken = dir, err
			}
			f.Places = append(f.Places, p)
		}
		if len(f.Places)+len(f.Bare) > most {
			return fmt.Errorf("there are more than %d repositories in %s. Choose a smaller folder", most, folder)
		}
		for _, e := range entries {
			if e.IsDir() && e.Name() != ".git" && e.Name() != "node_modules" {
				if err := walk(filepath.Join(dir, e.Name())); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(folder); err != nil {
		return Found{}, err
	}
	slices.SortFunc(f.Places, func(a, b Place) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(f.Bare)
	return f, nil
}

// Only gives the same without the repositories whose Git folder isn't in the folder, because only a worktree is. Those can't be used then, so nothing outside
// has to be opened for them.
func (f Found) Only() Found {
	f.Places = slices.Clone(f.Places)
	for i, p := range f.Places {
		if rel, err := filepath.Rel(f.Folder, p.Common); p.Common != "" && (err != nil || !filepath.IsLocal(rel)) {
			f.Places[i] = Place{Path: p.Path, Broken: errors.New("its Git folder is outside of the folder of the product")}
		}
	}
	return f
}

// List gives what is in a folder, and nothing for one that is gone or that is someone else's and closed, such as the data of a container.
//
// A closed folder of the person is an error. An agent can close one and open it again, so the next agent could change what is in it.
func List(dir string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	info, gone := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(gone, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil && gone == nil && !closed(info) {
		return entries, nil
	}
	if gone == nil && !own(info) && (err == nil || errors.Is(err, fs.ErrPermission)) {
		return entries, nil
	}
	if err = cmp.Or(err, gone); err == nil || errors.Is(err, fs.ErrPermission) {
		return nil, fmt.Errorf("%s can't be opened, so nobody knows whether there are repositories in it. Allow yourself to open it, or move it out of the folder", dir)
	}
	return nil, err
}

// Bare says whether that is in a Git folder. HEAD isn't asked for: an agent can take it away for a while.
func Bare(entries []fs.DirEntry) bool {
	is := map[string]bool{}
	for _, e := range entries {
		is[e.Name()] = e.IsDir()
	}
	config, ok := is["config"]
	return ok && !config && is["objects"] && is["refs"]
}

// Paths gives the folders of the repositories in a folder: no worktrees, and none that can't be used.
func Paths(ctx context.Context, folder string) ([]string, error) {
	found, err := Find(ctx, folder)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range found.Places {
		if !p.Worktree && p.Broken == nil {
			paths = append(paths, p.Path)
		}
	}
	return paths, nil
}

// Together gives the folders in a folder that belong to the repository that a path is in: its own, and that of each of its worktrees. It gives none for a
// path in no repository, and an error when it isn't sure.
func Together(ctx context.Context, folder, path string) ([]string, error) {
	found, err := Find(ctx, folder)
	if err != nil {
		return nil, err
	}
	of, err := found.Of(path)
	if err != nil {
		if of.Path == "" && !found.around(path) {
			return nil, nil
		}
		return nil, err
	}
	all := []string{}
	for _, p := range found.Places {
		if p.Broken == nil && p.Common == of.Common {
			all = append(all, p.Path)
		}
	}
	// One whose own folder isn't among them is a worktree of something elsewhere
	if !slices.ContainsFunc(found.Places, func(p Place) bool { return p.Broken == nil && !p.Worktree && p.Common == of.Common }) {
		return nil, fmt.Errorf("the repository of %s isn't in %s", path, folder)
	}
	return all, nil
}

// around says whether there is a .git in a path, or in a folder of f above it.
func (f Found) around(path string) bool {
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return true
		}
		if p == f.Folder || filepath.Dir(p) == p {
			return false
		}
	}
}

// At says what the .git in exactly this folder is. With an error, the Place still has what is known.
func At(path string) (Place, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Place{}, err
	}
	p, dot := Place{Path: path}, filepath.Join(path, ".git")
	info, err := os.Lstat(dot)
	switch {
	case err != nil:
		return p, err
	case info.IsDir():
		p.Git, p.Common = dot, dot
		if head, err := os.Lstat(filepath.Join(dot, "HEAD")); err != nil || head.IsDir() {
			return p, fmt.Errorf("%s isn't a repository", dot)
		}
		return p, nil
	case !info.Mode().IsRegular():
		return p, fmt.Errorf("%s is a link. Agents don't work in such repositories", dot)
	}
	// An agent could have written this file to have another folder opened. So the repository has to know this folder too
	unknown := fmt.Errorf("%s doesn't lead to a repository that knows this folder", dot)
	to, ok := strings.CutPrefix(line(dot), "gitdir: ")
	if !ok {
		return p, unknown
	}
	git := from(path, to)
	if git == "" {
		return p, unknown
	}
	if common := filepath.Dir(filepath.Dir(git)); filepath.Base(filepath.Dir(git)) == "worktrees" {
		// "commondir" is where Git takes the configuration from
		if from(git, line(filepath.Join(git, "gitdir"))) != dot || from(git, line(filepath.Join(git, "commondir"))) != common {
			return p, unknown
		}
		p.Git, p.Common, p.Worktree = git, common, true
		return p, nil
	}
	if tree := worktree(filepath.Join(git, "config")); tree == "" || from(git, tree) != path {
		return p, unknown
	}
	p.Git, p.Common = git, git // A submodule, or a repository with its Git folder elsewhere
	return p, nil
}

// Of gives the known one that a path is in. A worktree that was made since counts, when it is one of a known repository.
func (f Found) Of(path string) (Place, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Place{}, err
	}
	for p := path; ; p = filepath.Dir(p) {
		if rel, err := filepath.Rel(f.Folder, p); err != nil || !filepath.IsLocal(rel) {
			return Place{}, fmt.Errorf("%s isn't in a repository", path)
		}
		if i, known := slices.BinarySearchFunc(f.Places, p, func(one Place, p string) int { return strings.Compare(one.Path, p) }); known {
			return f.Places[i], f.Places[i].Broken
		}
		if _, err := os.Lstat(filepath.Join(p, ".git")); err != nil {
			continue
		}
		place, err := At(p)
		if err != nil {
			return place, err
		}
		if place.Worktree && f.knows(place.Common) {
			return place, nil
		}
		return Place{}, fmt.Errorf("the repository in %s wasn't there when the agent started", p)
	}
}

func (f Found) knows(common string) bool {
	is, err := os.Stat(common)
	return err == nil && (slices.ContainsFunc(f.Places, func(p Place) bool {
		one, err := os.Stat(p.Common)
		return p.Common != "" && err == nil && os.SameFile(is, one)
	}) || slices.ContainsFunc(f.Bare, func(b string) bool {
		one, err := os.Stat(b)
		return err == nil && os.SameFile(is, one)
	}))
}

// from is where a path leads that was written down in a folder, or "".
func from(base, p string) string {
	if p == "" {
		return ""
	}
	if p = filepath.FromSlash(p); !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	p, _ = filepath.EvalSymlinks(p)
	return p
}

// read gives the content of a small file, and never waits for a pipe.
func read(p string) ([]byte, error) {
	if info, err := os.Lstat(p); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("not a file")
	}
	f, err := open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// line is what a file of one line says, or nothing.
func line(p string) string {
	data, _ := read(p)
	if len(data) > 8192 {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// worktree gives core.worktree of a configuration of Git. It only has to understand how Git writes it: whatever is written in
// another way isn't confirmed then.
func worktree(config string) (value string) {
	data, _ := read(config)
	core := false
	for lines := bufio.NewScanner(bytes.NewReader(data)); lines.Scan(); {
		text := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(text, "[") {
			core = strings.EqualFold(text, "[core]")
			continue
		}
		name, v, ok := strings.Cut(text, "=")
		if core && ok && strings.EqualFold(strings.TrimSpace(name), "worktree") {
			value = strings.TrimSpace(v)
			if in, ok := strings.CutPrefix(value, `"`); ok {
				value = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(strings.TrimSuffix(in, `"`))
			}
		}
	}
	return value
}

// Tree is a worktree as its repository has it written down.
type Tree struct {
	Path   string // where it should be
	Locked bool   // Git never forgets it by itself, such as one on a disk that isn't always there
	There  bool   // it is there, and leads back to this repository
}

// Trees gives the worktrees that a repository knows, wherever they are. `common` is its Git folder.
func Trees(common string) ([]Tree, error) {
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []Tree
	for _, e := range entries {
		git := filepath.Join(common, "worktrees", e.Name())
		dot := filepath.FromSlash(line(filepath.Join(git, "gitdir")))
		if dot == "" {
			continue
		}
		if !filepath.IsAbs(dot) {
			dot = filepath.Join(git, dot)
		}
		t := Tree{Path: filepath.Dir(dot)}
		_, err := os.Lstat(filepath.Join(git, "locked"))
		t.Locked = err == nil
		if at, err := At(t.Path); err == nil && at.Git == git {
			t.Path, t.There = at.Path, true
		}
		all = append(all, t)
	}
	return all, nil
}

// Leads gives the places that the Git settings of a place lead to, as they are written there, each with the folder that it counts from: Git folders that
// are elsewhere, other repositories that it takes objects from, and folders in its configuration. For a worktree, those of its repository aren't among them.
func (p Place) Leads() (all []Lead) {
	if to, ok := strings.CutPrefix(line(filepath.Join(p.Path, ".git")), "gitdir: "); ok && !p.Worktree {
		all = append(all, Lead{p.Path, filepath.FromSlash(to)})
	}
	if git := p.Git; git != "" {
		data, _ := read(filepath.Join(git, "objects", "info", "alternates"))
		for to := range strings.Lines(string(data)) {
			if to = strings.TrimSpace(to); to != "" && !strings.HasPrefix(to, "#") {
				all = append(all, Lead{filepath.Join(git, "objects"), filepath.FromSlash(to)})
			}
		}
		for _, name := range []string{"config", "config.worktree"} {
			data, _ := read(filepath.Join(git, name))
			for text := range strings.Lines(string(data)) {
				_, to, ok := strings.Cut(text, "=")
				to = strings.TrimPrefix(strings.Trim(strings.TrimSpace(to), `"`), "file://")
				to = filepath.FromSlash(strings.ReplaceAll(to, `\\`, `\`))
				up := ".." + string(filepath.Separator)
				if !ok || !filepath.IsAbs(to) && !strings.HasPrefix(to, up) {
					continue
				}
				// A path of the configuration counts from the folder of the project, but "worktree" of a submodule from its Git folder
				from := cmp.Or(p.Path, git)
				if key, _, _ := strings.Cut(text, "="); strings.EqualFold(strings.TrimSpace(key), "worktree") {
					from = git
				}
				all = append(all, Lead{from, to})
			}
		}
	}
	return all
}

// Lead is a path that is written down somewhere. From is the folder that it counts from when it isn't a full one.
type Lead struct{ From, To string }

// In says whether something is in a folder, or is that folder. It goes by which folder it is and not only by its name: on macOS and Windows, a name with
// other capitals is the same folder.
func In(path, folder string) bool {
	if rel, err := filepath.Rel(folder, path); err == nil && filepath.IsLocal(rel) {
		return true
	}
	is, err := os.Stat(folder)
	if err != nil {
		return false
	}
	for at := path; ; at = filepath.Dir(at) {
		if info, err := os.Stat(at); err == nil && os.SameFile(info, is) {
			return true
		}
		if filepath.Dir(at) == at {
			return false
		}
	}
}
