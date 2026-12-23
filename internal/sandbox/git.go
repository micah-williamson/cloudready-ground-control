package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// spot is a folder, and the names in it that make Git or Claude Code run something later. An agent that could change those would get
// out of the sandbox with the next git command of the person, in any of their projects. README.md says what is left.
type spot struct {
	base  string // the folder of a project, or a Git folder
	dir   string // base, or in it
	names []string
	git   bool
}

var (
	// "commondir" makes git take the configuration from elsewhere. In a repository of its own it is never there
	gitNames  = []string{"config", "hooks", "config.worktree", "commondir"}
	treeNames = []string{"commondir", "gitdir", "config.worktree"}
)

// gitFolders are those of all repositories, with those of submodules. Worktrees share the one of their repository.
func (b *box) gitFolders() (list []string) {
	add := func(p string) {
		if p != "" && !slices.Contains(list, p) {
			list = append(append(list, p), modules(filepath.Join(p, "modules"))...)
		}
	}
	for _, p := range b.config.Found.Places {
		add(p.Common)
	}
	for _, p := range b.config.Found.Bare {
		add(p)
	}
	slices.Sort(list)
	return slices.Compact(list)
}

// outside are the Git folders that aren't in the folder of the agent, because only a worktree is.
func (b *box) outside() (list []string) {
	for _, p := range b.config.Found.Places {
		if p.Common != "" && p.Broken == nil && !within(p.Common, b.Folder) && !slices.Contains(list, p.Common) {
			list = append(list, p.Common)
		}
	}
	return list
}

// roots are the folders where Claude Code or git could be started: that of the agent, and those of all projects in it.
func (b *box) roots() []string {
	list := []string{b.Folder}
	for _, p := range b.config.Found.Places {
		if p.Path != b.Folder {
			list = append(list, p.Path)
		}
	}
	return list
}

// inRoots is what is protected in the folders of projects.
//
// This also goes for each worktree that is there at the start: it is the person's by then. The price is that the agent can't remove it.
func (b *box) inRoots() (list []spot) {
	for _, root := range b.roots() {
		in := map[string][]string{}
		dot := filepath.Join(root, ".git")
		if info, err := os.Lstat(dot); err != nil && root == b.Folder || err == nil && !info.IsDir() { // A folder is written to all the time
			in[root] = append(in[root], ".git")
		}
		for _, p := range b.config.Protect {
			p = filepath.Join(root, p)
			in[filepath.Dir(p)] = append(in[filepath.Dir(p)], filepath.Base(p))
		}
		for _, dir := range slices.Sorted(keys(in)) {
			list = append(list, spot{base: root, dir: dir, names: in[dir]})
		}
	}
	return list
}

func keys(m map[string][]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// inGit is what is protected in Git folders, for systems whose rules are about full paths.
func (b *box) inGit() (list []spot) {
	for _, git := range b.gitFolders() {
		os.Mkdir(filepath.Join(git, "hooks"), 0o755) // Mostly it is there. A rule for a folder is simpler than one for what could become one
		list = append(list, spot{git, git, gitNames, true})
		trees, _ := os.ReadDir(filepath.Join(git, "worktrees"))
		for _, tree := range trees {
			list = append(list, spot{git, filepath.Join(git, "worktrees", tree.Name()), treeNames, true})
		}
	}
	return list
}

// protected gives full paths, and notes for Appeared what isn't there yet.
func (b *box) protected(spots []spot) (paths []string) {
	for _, s := range spots {
		for _, name := range s.names {
			if p := filepath.Join(s.dir, name); real(s.base, p) {
				paths = append(paths, p)
			} else {
				b.risky = append(b.risky, p)
			}
		}
	}
	return paths
}

// modules finds the Git folders of submodules. The name of one can have slashes in it, and one can have others in it.
func modules(dir string) (found []string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		one := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			continue
		}
		if info, err := os.Lstat(filepath.Join(one, "HEAD")); err != nil || !info.Mode().IsRegular() {
			found = append(found, modules(one)...)
			continue
		}
		found = append(append(found, one), modules(filepath.Join(one, "modules"))...)
	}
	return found
}

// slashed is a path in a folder, as Linux and Git write it.
func slashed(folder, p string) string {
	rel, _ := filepath.Rel(folder, p)
	return strings.TrimPrefix(filepath.ToSlash(rel), "./")
}
