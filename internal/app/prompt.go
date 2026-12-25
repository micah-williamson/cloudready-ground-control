package app

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// whoReads is said before someone writes a text for agents. The window has the same.
const whoReads = "Everyone who can use this Outpost can read it, in every product. Don’t put passwords or keys in it."

// prompt shows both parts of what agents here are told first, or has the person change their own.
func (a App) prompt(ctx context.Context, arguments []string) error {
	var edit bool
	var named string
	if _, err := a.flags("prompt", arguments, func(set *flag.FlagSet) {
		set.BoolVar(&edit, "edit", false, "Change your part in your editor, which is the one in $VISUAL or $EDITOR")
		set.StringVar(&named, "product", "", "The product whose agents you want to read Outpost’s part for, by its name")
	}); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if edit {
		if named != "" {
			return errors.New("your part is the same for all products, so --edit goes without --product")
		}
		return a.editPrompt(ctx, now.Prompt)
	}
	id, whose := "", "all products"
	if named != "" || len(now.Products) == 1 {
		p, err := productOf(now, named)
		if err != nil {
			return err
		}
		id, whose = p.ID, p.Name
	} else if len(now.Products) > 0 {
		id, whose = now.Products[0].ID, now.Products[0].Name
	}
	told, err := control.Told(ctx, control.Config{Store: a.Store, Runner: a.Runner, Repositories: a.Repositories, NoSandbox: noSandbox()}, now, id)
	if err != nil { // the part of the person can be read all the same
		told = fmt.Sprintf("It can’t be read: %v.", err)
	}
	yours := now.Prompt
	if yours == "" {
		yours = "Nothing yet. Tell agents what this computer has and what they can try."
	}
	fmt.Fprintf(a.Out, "YOUR PART, for every agent here. To change it, run: outpost prompt --edit\n\n%s\n\n", yours)
	fmt.Fprintf(a.Out, "OUTPOST’S PART, for your agents of %s. Outpost writes it from your settings, so it can’t be edited.\n", whose)
	if named == "" && len(now.Products) > 1 {
		fmt.Fprintln(a.Out, "For another product, run: outpost prompt --product <name>")
	}
	fmt.Fprintf(a.Out, "\n%s\n", strings.TrimRight(told, "\n"))
	return nil
}

func (a App) editPrompt(ctx context.Context, before string) error {
	folder, err := os.MkdirTemp(a.Store.Folder, settings.Drafts) // in the one that only this person can open, and agents can't
	if err != nil {
		return err
	}
	if err := private.Folder(folder); err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(folder) // with what the editor put beside it
		}
	}()
	file := filepath.Join(folder, "starting-prompt.txt")
	if err := os.WriteFile(file, []byte(before+"\n"), 0o600); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, whoReads)
	for {
		if err := a.Edit(ctx, file); err != nil {
			return fmt.Errorf("the editor didn’t work, so nothing was changed: %w", err)
		}
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		text = bytes.TrimPrefix(text, []byte("\ufeff")) // some editors of Windows begin a file with it
		same := false
		_, wrong := a.Store.Change(func(s *settings.Settings) error {
			was := s.Prompt
			err := s.SetPrompt(string(text))
			same = s.Prompt == was
			return err
		})
		if wrong == nil && same {
			fmt.Fprintln(a.Out, "Nothing was changed. If your editor didn’t wait until you closed the file, tell it to, such as: EDITOR=\"code --wait\" outpost prompt --edit")
			return nil
		}
		if wrong == nil {
			a.journal().Write("Changed the starting prompt")
			fmt.Fprintln(a.Out, "Saved. Every agent that starts here from now on is told that.")
			return a.changed()
		}
		keep = true // until it is known that they don't want it any more
		answer, err := a.Terminal.Ask(ctx, ask.Question{Title: fmt.Sprintf("Not saved: %v.", wrong), Text: "Your text is still there. Edit it again?", Yes: "Edit", No: "Discard"})
		switch {
		case err != nil || answer == ask.None:
			return fmt.Errorf("not saved: %w. Your text is still in %s", wrong, settings.Show(file))
		case answer == ask.No:
			keep = false
			return errors.New("not saved. The text that was there before stays")
		}
		keep = false
	}
}

// Editor has the person change a file in the editor of their choice, in this terminal, and comes back when they closed it.
func Editor(ctx context.Context, file string) error {
	command, err := editor(ctx, file, os.Getenv, exec.LookPath)
	if err != nil {
		return err
	}
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	pressed := make(chan os.Signal, 1) // Ctrl+C is for the editor. Without this it would end only Outpost, and leave the file there
	signal.Notify(pressed, os.Interrupt)
	defer signal.Stop(pressed)
	return command.Run()
}

func editor(ctx context.Context, file string, variable func(string) string, look func(string) (string, error)) (*exec.Cmd, error) {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		wanted := strings.TrimSpace(variable(name))
		switch {
		case wanted == "":
		case runtime.GOOS != "windows": // it can have arguments, and quotes, as for all programs that use it
			return exec.CommandContext(ctx, "/bin/sh", "-c", wanted+` "$1"`, "sh", file), nil
		default:
			if path, err := look(wanted); err == nil { // it can have spaces in it, such as C:\Program Files
				return exec.CommandContext(ctx, path, file), nil
			}
			parts := strings.Fields(wanted)
			return exec.CommandContext(ctx, strings.Trim(parts[0], `"`), append(parts[1:], file)...), nil
		}
	}
	usual := []string{"nano", "vi"}
	if runtime.GOOS == "windows" {
		usual = []string{"notepad.exe"}
	}
	for _, name := range usual {
		if path, err := look(name); err == nil {
			return exec.CommandContext(ctx, path, file), nil
		}
	}
	return nil, errors.New("there is no editor. Say which one with EDITOR=<program>")
}
