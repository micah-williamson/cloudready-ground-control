package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// gitPaths are the parts of a repository that make git run something. An agent that could write them would get out of the
// sandbox with the next git command of the person. Nothing here is a guarantee: README.md says what is left.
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
	return paths, nil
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
	line := func(p string) string {
		data, _ := os.ReadFile(p)
		return strings.TrimSpace(string(data))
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
