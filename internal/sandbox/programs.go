package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Folders in the home folder that only have programs in them.
var knownPrograms = []string{".nvm/versions", ".rustup", ".pyenv", ".asdf", ".volta/bin", ".volta/tools", ".sdkman/candidates", ".bun/bin", ".deno/bin",
	".local/share/uv/python", ".local/share/uv/tools", ".local/share/mise/installs", ".local/share/pipx/venvs", ".local/pipx/venvs",
	".cache/ms-playwright", "Library/Caches/ms-playwright",
	"AppData/Local/Programs", "AppData/Local/ms-playwright", "AppData/Local/Microsoft/WinGet/Packages", "AppData/Roaming/npm", "AppData/Roaming/nvm", "scoop/apps"}

// Programs finds the programs that the person has in the home folder, from PATH and the folders that are known, for Config.Programs.
// It opens as little as it can: ~/.cargo has a login beside its programs, and ~/.local has all kinds of data.
func Programs() (found []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		return nil
	}
	add := func(p string) {
		if p != home && within(p, home) && !slices.Contains(found, p) {
			if _, err := os.Stat(p); err == nil {
				found = append(found, p)
			}
		}
	}
	for _, k := range knownPrograms {
		add(filepath.Join(home, k))
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil || !filepath.IsAbs(dir) || !within(dir, home) || dir == home {
			continue
		}
		add(installation(dir))
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			// Such as ~/.local/bin/claude, which is a link to ~/.local/share/claude/versions/2.1.356
			if p, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name())); err == nil && !within(p, dir) {
				if whole := installation(filepath.Dir(p)); whole != filepath.Dir(p) {
					add(whole)
				} else {
					add(p)
				}
			}
		}
	}
	// What is in another one is open already
	return slices.DeleteFunc(slices.Clone(found), func(p string) bool {
		return slices.ContainsFunc(found, func(o string) bool { return o != p && within(p, o) })
	})
}

// installation is the folder above bin when that is one program with its parts, such as Go or Node.js.
func installation(dir string) string {
	up := filepath.Dir(dir)
	if filepath.Base(dir) != "bin" || strings.HasPrefix(filepath.Base(up), ".") {
		return dir
	}
	if _, err := os.Lstat(filepath.Join(up, ".git")); err == nil {
		return dir // The source of a program, with all that is beside it
	}
	for _, part := range []string{"lib", "pkg/tool", "jre", "jmods"} {
		if _, err := os.Stat(filepath.Join(up, part)); err == nil {
			return up
		}
	}
	return dir
}
