package moves

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func renameNew(from, to string) error { return unix.RenamexNp(from, to, unix.RENAME_EXCL) }

// programs gives what the programs of this person have open: where they work, what they run, and their files. lsof is a part of macOS.
func programs(ctx context.Context) (all []use, err error) {
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	// It ends with 1 when it couldn't look at one of them
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-w", "-n", "-P", "-u", fmt.Sprint(os.Getuid()), "-F", "pcn").Output()
	if _, ended := errors.AsType[*exec.ExitError](err); err != nil && (!ended || len(out) == 0) {
		return nil, err
	}
	name, self := "", false
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "p"):
			self = line[1:] == fmt.Sprint(os.Getpid())
		case strings.HasPrefix(line, "c"):
			name = line[1:]
		case strings.HasPrefix(line, "n/") && !self:
			all = append(all, use{name, line[1:]})
		}
	}
	return all, ctx.Err()
}

// mounts isn't needed here: macOS refuses to move a folder that has another disk in it, and then all of it goes back.
func mounts() []string { return nil }
