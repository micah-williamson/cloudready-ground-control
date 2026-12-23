package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-ground-control/internal/repositories"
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

// quick are folders of a Git folder that are used a lot, and have nothing in them that runs.
var quick = []string{"objects", "lfs", "refs"}

// usual are the folders of a Git folder that have no others in them. Those in "worktrees" are found by themselves.
var usual = append([]string{"hooks", "info", "logs", "worktrees"}, quick...)

// gitFolders are those of all repositories, with those of submodules. Worktrees share the one of their repository.
func (b *box) gitFolders() (list []string) {
	add := func(p string) {
		if p != "" && !slices.Contains(list, p) {
			list = append(append(list, p), b.modules(filepath.Join(p, "modules"), false)...)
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
	}
	return b.inGitNow()
}

func (b *box) inGitNow() (list []spot) {
	for _, git := range b.gitFolders() {
		list = append(list, spot{git, git, gitNames, true})
		trees := b.list(filepath.Join(git, "worktrees"))
		for _, tree := range trees {
			list = append(list, spot{git, filepath.Join(git, "worktrees", tree.Name()), treeNames, true})
		}
	}
	return list
}

// closable is what is protected, for systems whose rules are about names in folders. In `missing` are folders that have to be there first,
// with the files that would be in them.
func (b *box) closable() (spots []spot, missing map[string][]string) {
	missing = map[string][]string{}
	for _, s := range slices.Concat(b.inRoots(), b.inGit()) {
		if !real(s.base, s.dir) {
			first := s.dir
			for up := filepath.Dir(first); up != s.base && !exists(up); up = filepath.Dir(up) {
				first = up
			}
			for _, name := range s.names {
				p := filepath.Join(s.dir, name)
				if exists(first) { // A link: what it leads to can't be protected here
					b.risky = append(b.risky, p)
				} else {
					missing[first] = append(missing[first], p)
				}
			}
			continue
		}
		spots = append(spots, s)
		for _, name := range s.names {
			b.closed(filepath.Join(s.dir, name))
		}
	}
	return spots, missing
}

// closed notes that something has a rule. The check at the start tries whether it counts.
func (b *box) closed(p string) {
	if info, err := os.Lstat(p); err != nil {
		return
	} else if info.Mode().IsRegular() {
		b.Mounts.Files = append(b.Mounts.Files, p)
	} else if info.Mode()&os.ModeSymlink != 0 {
		b.risky = append(b.risky, p) // The link stays as it is, but what it leads to can be a file of the project
	}
}

// top is the folder that is opened and has p in it.
func top(opened []string, p string) (top string) {
	for _, o := range opened {
		if within(p, o) && len(o) > len(top) {
			top = o
		}
	}
	return top
}

// list gives what is in a folder. What can't be looked at is an error of the whole box, see finish.
func (b *box) list(dir string) []os.DirEntry {
	entries, err := repositories.List(dir)
	if err != nil {
		b.unknown = err
	}
	return entries
}

// modules finds the Git folders of submodules. The name of one can have slashes in it, and one can have others in it. An agent can make what looks
// like one around others, so all is looked at but the folders that each one has. `git` says that dir is one itself.
func (b *box) modules(dir string, git bool) (found []string) {
	for _, e := range b.list(dir) {
		if !e.IsDir() || git && slices.Contains(usual, e.Name()) {
			continue
		}
		one := filepath.Join(dir, e.Name())
		head, err := os.Lstat(filepath.Join(one, "HEAD"))
		is := err == nil && head.Mode().IsRegular() || repositories.Bare(b.list(one))
		if is {
			found = append(found, one)
		}
		found = append(found, b.modules(one, is)...)
	}
	return found
}

// slashed is a path in a folder, as Linux and Git write it.
func slashed(folder, p string) string {
	rel, _ := filepath.Rel(folder, p)
	return strings.TrimPrefix(filepath.ToSlash(rel), "./")
}
