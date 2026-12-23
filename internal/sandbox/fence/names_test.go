package fence

import "testing"

func TestNames(t *testing.T) {
	n := newNames([]string{"config", "hooks", "worktrees/*/gitdir", "modules/lib/part/config"})
	for name, want := range map[string]bool{"config": true, "CONFIG": true, "\u017fonfig": false, "hoo\u212as": true, "config.lock": true, "config.worktree": true, ".config.swp": true, "hooks": true, "HEAD": false, "conf": false, "worktrees": false} {
		if got := n.keeps(name); got != want {
			t.Error(name, got)
		}
	}
	trees := n.on("Worktrees")
	if trees.keeps("x") || !trees.on("x").keeps("gitdir") || trees.on("x").keeps("HEAD") {
		t.Error("worktrees")
	}
	trees.made("mine", 7)
	if trees.on("mine").keeps("gitdir") || trees.on("mine").on("gitdir") != nil || !trees.on("other").keeps("gitdir.lock") {
		t.Error("a worktree of its own")
	}
	if trees.seen("mine", 7); trees.on("mine") != nil {
		t.Error("it is still its own")
	}
	if trees.seen("Mine", 8); !trees.on("mine").keeps("gitdir") {
		t.Error("another folder with the name")
	}
	trees.made("again", 9)
	if trees.gone("again"); !trees.on("again").keeps("gitdir") {
		t.Error("a name that was given back")
	}
	if trees.gone("other"); !trees.on("other").keeps("gitdir") {
		t.Error("one that it never had")
	}
	if n.on("modules").on("lib").on("part") == nil || !n.on("modules").on("lib").on("part").keeps("config") || n.on("modules").on("new") != nil || n.on("refs") != nil {
		t.Error("modules")
	}
}
