//go:build darwin

package desktop

import (
	"context"
	"os"
	"os/exec"
	"strings"

	"github.com/micah-williamson/cloudready-ground-control/internal/ask"
)

// The texts are arguments, so that none of them is read as a script.
const dialog = `on run a
activate
set r to display dialog (item 1 of a) & return & return & (item 2 of a) with title (item 5 of a) buttons {item 4 of a, item 3 of a} default button 1 with icon note
return button returned of r
end run`

func question(ctx context.Context, q ask.Question) (ask.Answer, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", dialog, q.Title, q.Text, q.Yes, q.No, name).Output()
	switch {
	case err != nil:
		return ask.None, err
	case strings.TrimSpace(string(out)) == q.Yes:
		return ask.Yes, nil
	}
	return ask.No, nil
}

func open(address string, _ func(string, ...any)) error {
	return exec.Command("/usr/bin/open", address).Run()
}

func screen() []string { return os.Environ() }
