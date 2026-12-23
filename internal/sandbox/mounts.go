package sandbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/oknormal/cloudready-ground-control/internal/sandbox/fence"
)

// mounts is what protects the projects on Linux, and what the check at the start tries on every system. sandbox-net makes them once, and all
// boxes of the agent get them with the folder.
//
// Git folders and .claude are behind a fence: see its package. That leaves the files in the folder of a project itself, such as .mcp.json. A fence
// around a whole project would make everything in it slower, so these are read-only mounts. Linux drops such a mount when somebody
// outside replaces the file, and sandbox-keep makes it again.
type mounts struct {
	Shared []string       // The folder of the agent, and Git folders outside of it
	Fences []fence.Folder // What is shown through a fence
	Steps  []step
	Files  []string // All files that nothing in a box can write to, on every system
	Names  []string // macOS: names that nothing in a box can make. Nothing has them yet
	Still  []string // macOS: folders that nothing in a box can move or remove
}

type step struct {
	Kind  string
	Path  string
	Fence int // For behind
}

const (
	still  = "still"  // The folder gets a mount of its own, so that nobody can rename it together with what is in it
	behind = "behind" // The folder is shown through a fence
	direct = "direct" // A folder in a fence that is as it is, because nothing in it has to be protected and it has to be fast
	fixed  = "fixed"  // The file is read-only
)

// mostMounts keeps a start short: with more, making the boxes takes longer and longer. As many repositories as are looked for fit, with usual ones.
const mostMounts = 6000

func (m mounts) fixed() (list []string) {
	for _, s := range m.Steps {
		if s.Kind == fixed {
			list = append(list, s.Path)
		}
	}
	return list
}

// hold checks in a box that nothing of it can be changed.
func (m mounts) hold() error {
	try := func(p string, flags int) error {
		if f, err := os.OpenFile(p, flags, 0o600); err == nil {
			f.Close()
			return fmt.Errorf("a command could change %s. So the agent isn't started", p)
		}
		return nil
	}
	for _, p := range m.Files {
		if err := try(p, os.O_WRONLY); err != nil {
			return err
		}
	}
	create := func(p string) error {
		err := try(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			os.Remove(p)
		}
		return err
	}
	for _, p := range m.Names {
		if err := create(p); err != nil {
			return err
		}
	}
	// A rule is asked before the system looks whether the folder is empty. Without a rule, one that is empty would be gone here, which is no loss
	for _, p := range m.Still {
		if err := syscall.Rmdir(p); err == nil || !errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("a command could move %s. So the agent isn't started", p)
		}
	}
	for _, f := range m.Fences {
		if !exists(f.Path) {
			return fmt.Errorf("a command can't open %s", f.Path)
		}
		for _, keep := range f.Keep {
			if strings.Contains(keep, "*") {
				continue
			}
			if err := create(filepath.Join(f.Path, keep) + ".ground-control-check"); err != nil {
				return err
			}
		}
	}
	return nil
}
