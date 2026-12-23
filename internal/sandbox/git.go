package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// gitPaths are the parts of a repository that make git run something. An agent that could write them would get out of the
// sandbox with the next git command of the person. Nothing here is a guarantee: README.md says what is left.
//
// That goes for submodules too, and for worktrees outside of the folder. One inside of it can be changed anyway, and has to be possible to remove.
func gitPaths(folder string) ([]string, error) {
	git, err := gitDir(folder)
	if err != nil {
		return nil, err
	}
	paths := []string{filepath.Join(folder, ".git")}
	if git == "" {
		return paths, nil // Only to notice when one appears
	}
	if info, err := os.Lstat(paths[0]); err == nil && info.IsDir() {
		paths = nil // It is written to all the time
	}
	hooks := filepath.Join(git, "hooks")
	if err := os.Mkdir(hooks, 0o755); err != nil && !os.IsExist(err) {
		return nil, err
	}
	// "commondir" makes git take the configuration from elsewhere. In a repository of its own it is never there
	for _, p := range []string{"config", "hooks", "config.worktree", "commondir"} {
		paths = append(paths, filepath.Join(git, p))
	}
	trees, _ := os.ReadDir(filepath.Join(git, "worktrees"))
	for _, tree := range trees {
		if at := line(filepath.Join(git, "worktrees", tree.Name(), "gitdir")); at != "" {
			if !filepath.IsAbs(at) {
				at = filepath.Join(git, "worktrees", tree.Name(), at)
			}
			if within(at, folder) {
				continue
			}
		}
		for _, p := range []string{"commondir", "gitdir", "config.worktree"} {
			paths = append(paths, filepath.Join(git, "worktrees", tree.Name(), p))
		}
	}
	return append(paths, modules(filepath.Join(git, "modules"))...), nil
}

// modules finds the parts of submodules. The name of one can have slashes in it, and one can have others in it.
func modules(dir string) (paths []string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		one := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			continue
		}
		if info, err := os.Lstat(filepath.Join(one, "HEAD")); err != nil || !info.Mode().IsRegular() {
			paths = append(paths, modules(one)...)
			continue
		}
		for _, p := range []string{"config", "hooks", "config.worktree", "commondir"} {
			paths = append(paths, filepath.Join(one, p))
		}
		paths = append(paths, modules(filepath.Join(one, "modules"))...)
	}
	return paths
}

// gitDir is the folder with the repository of a folder, or "" without one. For a worktree it is that of the main folder, elsewhere.
func gitDir(folder string) (string, error) {
	dot := filepath.Join(folder, ".git")
	info, err := os.Lstat(dot)
	switch {
	case os.IsNotExist(err):
		return "", nil
	case err != nil:
		return "", err
	case info.IsDir():
		return dot, nil
	case !info.Mode().IsRegular():
		return "", fmt.Errorf("%s is a link. Agents don't work in such folders", dot)
	}

	from := func(base, p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, p)
		}
		p, _ = filepath.EvalSymlinks(p)
		return p
	}
	// An agent could have written this file to have another folder opened. So the repository has to know this worktree too
	own := from(folder, strings.TrimPrefix(line(dot), "gitdir: "))
	if own == "" || from(own, line(filepath.Join(own, "gitdir"))) != dot || filepath.Base(filepath.Dir(own)) != "worktrees" {
		return "", fmt.Errorf("%s doesn't lead to a repository that knows this folder", dot)
	}
	return filepath.Dir(filepath.Dir(own)), nil
}

// line is what a file of one line says, or nothing.
func line(p string) string {
	// Looked at first, because opening a pipe would wait for ever
	if info, err := os.Lstat(p); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, _ := os.ReadFile(p)
	return strings.TrimSpace(string(data))
}
