//go:build darwin

package desktop

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// The texts are arguments, so that none of them is read as a script.
const dialog = `on run a
activate
set all to {item 4 of a, item 3 of a}
if (item 6 of a) is not "" then set all to {item 4 of a, item 6 of a, item 3 of a}
set r to display dialog (item 1 of a) & return & return & (item 2 of a) with title (item 5 of a) buttons all default button 1 with icon note
return button returned of r
end run`

func question(ctx context.Context, q ask.Question, _ func(string)) (ask.Answer, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", dialog, q.Title, q.Text, q.Yes, q.No, name, q.Other).Output()
	switch {
	case err != nil:
		return ask.None, err
	case strings.TrimSpace(string(out)) == q.Yes:
		return ask.Yes, nil
	case q.Other != "" && strings.TrimSpace(string(out)) == q.Other:
		return ask.Other, nil
	}
	return ask.No, nil
}

// Closing it is error -128, which isn't a failure.
const chooser = `on run a
activate
try
return POSIX path of (choose folder with prompt (item 1 of a) default location (POSIX file (item 2 of a)))
on error number -128
return ""
end try
end run`

func chooseFolder(ctx context.Context, prompt, from string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", chooser, prompt, from).Output()
	return strings.TrimSuffix(string(out), "\n"), err
}

// It gives false when it was closed.
const limiter = `on run a
activate
set r to choose from list (items 4 thru -1 of a) with title (item 1 of a) with prompt (item 2 of a) default items {item 3 of a}
if r is false then return ""
return item 1 of r
end run`

func chooseLimit(ctx context.Context, now int, choices []int) (int, error) {
	arguments := []string{"-e", limiter, limitTitle, limitText, strconv.Itoa(now)}
	for _, n := range choices {
		arguments = append(arguments, strconv.Itoa(n))
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", arguments...).Output()
	if chosen := strings.TrimSpace(string(out)); err == nil && chosen != "" {
		return strconv.Atoi(chosen)
	}
	return 0, err
}

func open(address string, _ func(string, ...any)) error {
	return exec.Command("/usr/bin/open", address).Run()
}

func screen() []string { return os.Environ() }

const alert = `on run a
activate
display dialog (item 1 of a) & return & return & (item 2 of a) with title (item 3 of a) buttons {"OK"} default button 1 with icon caution
end run`

func message(ctx context.Context, title, text string) error {
	return exec.CommandContext(ctx, "/usr/bin/osascript", "-e", alert, title, text, name).Run()
}

// lacks says nothing: the web view is a part of macOS.
func lacks(string) sandbox.Problem { return sandbox.Problem{} }

// WindowProblems says what the window lacks on this computer.
func (*Desktop) WindowProblems() []sandbox.Problem { return nil }

// quietly is only for Linux: here the window opens by itself for a question, and leaves the keyboard alone.
func quietly() func(context.Context, ask.Question) (string, bool, error) { return nil }
