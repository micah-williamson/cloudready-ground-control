package moves

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func renameNew(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}

// programs gives what the programs of this person have open: where they work, what they run, and their files. Those of others can't be seen.
func programs(ctx context.Context) (all []use, err error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err != nil || pid == os.Getpid() {
			continue
		}
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		at := filepath.Join("/proc", e.Name())
		name, _ := os.ReadFile(filepath.Join(at, "comm"))
		add := func(path string) {
			if filepath.IsAbs(path) {
				all = append(all, use{strings.TrimSpace(string(name)), strings.TrimSuffix(path, " (deleted)")})
			}
		}
		links := []string{"cwd", "exe"}
		files, _ := os.ReadDir(filepath.Join(at, "fd"))
		for _, f := range files {
			links = append(links, "fd/"+f.Name())
		}
		for _, l := range links {
			path, _ := os.Readlink(filepath.Join(at, l))
			add(path)
		}
		maps, _ := os.ReadFile(filepath.Join(at, "maps"))
		for line := range strings.Lines(string(maps)) {
			if i := strings.IndexByte(line, '/'); i >= 0 {
				add(strings.TrimSuffix(line[i:], "\n"))
			}
		}
	}
	return all, nil
}

// mounts gives where other disks and folders are mounted.
func mounts() (all []string) {
	data, _ := os.ReadFile("/proc/self/mountinfo")
	for line := range strings.Lines(string(data)) {
		if fields := strings.Fields(line); len(fields) > 4 {
			all = append(all, strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(fields[4]))
		}
	}
	return all
}
