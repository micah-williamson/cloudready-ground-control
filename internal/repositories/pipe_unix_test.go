//go:build !windows

package repositories

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestPipes(t *testing.T) {
	_, dev := folder(t)
	shop := repository(t, filepath.Join(dev, "shop"))
	tree := filepath.Join(dev, "tree")
	git(t, shop, "worktree", "add", "-q", tree)
	os.Mkdir(filepath.Join(dev, "pipe"), 0o755)
	os.Remove(filepath.Join(shop, ".git", "worktrees", "tree", "gitdir"))
	for _, p := range []string{filepath.Join(dev, "pipe", ".git"), filepath.Join(shop, ".git", "worktrees", "tree", "gitdir")} {
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Skip(err)
		}
	}
	found, err := Find(t.Context(), dev)
	if err != nil || len(found.Places) != 3 || found.Places[0].Broken == nil || found.Places[1].Broken != nil || found.Places[2].Broken == nil {
		t.Error(found, err)
	}
}
