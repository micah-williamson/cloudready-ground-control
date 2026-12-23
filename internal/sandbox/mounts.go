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

// mounts is what protects the projects on Linux. sandbox-net makes them once, and all boxes of the agent get them with the folder.
//
// Git folders and .claude are behind a fence: see its package. That leaves the files in the folder of a project itself, such as .mcp.json. A fence
// around a whole project would make everything in it slower, so these are read-only mounts. Linux drops such a mount when somebody
// outside replaces the file, and sandbox-keep makes it again.
type mounts struct {
	Shared []string       // The folder of the agent, and Git folders outside of it
	Fences []fence.Folder // What is shown through a fence
	Steps  []step
}

type step struct {
	Kind  string
	Path  string
	Fence int // For behind
}

const (
	stay   = "stay"   // The folder gets a mount of its own, so that nobody can rename it together with what is in it
	behind = "behind" // The folder is shown through a fence
	direct = "direct" // A folder in a fence that is as it is, because nothing in it has to be protected and it has to be fast
	fixed  = "fixed"  // The file is read-only
)

// mostMounts keeps a start short: with more, making the boxes takes longer and longer.
const mostMounts = 2500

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
		f, err := os.OpenFile(p, flags|syscall.O_NONBLOCK, 0o600)
		if err == nil {
			f.Close()
			return fmt.Errorf("a command could change %s. So the agent isn't started", p)
		}
		return nil
	}
	for _, p := range m.fixed() {
		if err := try(p, os.O_WRONLY); err != nil {
			return err
		}
	}
	for _, f := range m.Fences {
		for _, keep := range f.Keep {
			if strings.Contains(keep, "*") {
				continue
			}
			p := filepath.Join(f.Path, keep)
			if _, err := os.Lstat(f.Path); errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("a command can't open %s", f.Path)
			}
			if err := try(p, os.O_WRONLY); err != nil {
				return err
			}
			if err := try(p+".ground-control-check", os.O_WRONLY|os.O_CREATE|os.O_EXCL); err != nil {
				os.Remove(p + ".ground-control-check")
				return err
			}
		}
	}
	return nil
}
