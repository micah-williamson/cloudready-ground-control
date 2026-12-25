package moves

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// git runs one in a folder. It runs nothing of the project: what an agent of before could have written there doesn't count.
func git(ctx context.Context, folder string, arguments ...string) (string, error) {
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-c", "safe.bareRepository=all", "-c", "core.hooksPath=" + os.DevNull}, arguments...)...)
	cmd.Dir = folder
	for _, one := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(one), "GIT_") {
			cmd.Env = append(cmd.Env, one)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	hide(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", arguments[0], err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// usable says whether there is a Git that can repair worktrees after both sides moved.
func usable(ctx context.Context) error {
	said, err := git(ctx, os.TempDir(), "version")
	if err != nil {
		return fmt.Errorf("the worktrees need Git to find their repository again, and it doesn't run here: %w", err)
	}
	var major, minor int
	if _, err := fmt.Sscanf(strings.TrimPrefix(said, "git version "), "%d.%d", &major, &minor); err != nil || major < 2 || major == 2 && minor < 31 {
		return errors.New("the worktrees need Git 2.31 or later to find their repository again")
	}
	return nil
}

// repair makes the worktrees and their repositories find each other again. `now` gives where a path from before the move is now.
func (r *Record) repair(ctx context.Context, now func(string) string) error {
	var failed []error
	for _, one := range r.Repairs {
		trees := make([]string, len(one.Trees))
		wrong := false
		check := func() bool {
			for i, t := range one.Trees {
				trees[i] = now(t)
				at, err := repositories.At(trees[i])
				if err != nil || at.Common != now(one.Path) {
					return false
				}
			}
			return true
		}
		if check() { // such as when both sides only know the way from one to the other
			continue
		}
		for i, t := range one.Trees {
			trees[i] = now(t)
		}
		_, err := git(ctx, now(one.Path), append([]string{"worktree", "repair"}, trees...)...)
		if wrong = !check(); wrong {
			if err == nil {
				err = errors.New("git worktree repair didn't help")
			}
			failed = append(failed, fmt.Errorf("the worktrees of %s don't find it again: %w", show(filepath.Clean(now(one.Path))), err))
		}
	}
	return errors.Join(failed...)
}
