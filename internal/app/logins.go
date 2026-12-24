package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func (a App) logins(ctx context.Context, arguments []string) error {
	var add, remove []string
	if _, err := a.flags("logins", arguments, func(set *flag.FlagSet) {
		into := func(list *[]string) func(string) error {
			return func(path string) error {
				if path == "" {
					return errors.New("the path is missing")
				}
				*list = append(*list, settings.Typed(a.Folder, path))
				return nil
			}
		}
		set.Func("add", "A file or folder with a login that agents may read for deploying, such as ~/.aws. You are asked first", into(&add))
		set.Func("remove", "One that they may not read any more", into(&remove))
	}); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(add)+len(remove) == 0 {
		a.showLogins(now)
		return nil
	}
	for i, path := range add {
		if add[i], err = a.Store.Login(path); err != nil {
			return err
		}
	}
	if len(add) > 0 {
		yes, err := a.decide(ctx, ask.Question{Title: "Open for deploying?", Text: opening(now, add), Yes: "Open", No: "Cancel"})
		if err != nil {
			return err
		}
		if !yes {
			return errors.New("cancelled. Nothing was changed")
		}
	}
	if now, err = a.changeLogins(add, remove); err != nil {
		return err
	}
	a.showLogins(now)
	fmt.Fprintln(a.Out, "\nThis counts for agents that start from now on. Those that run keep what they had.")
	return a.poke()
}

// opening is what the person agrees to.
func opening(now settings.Settings, paths []string) string {
	git := slices.ContainsFunc(paths, settings.ForGit)
	text := fmt.Sprintf("Agents can then read %s. %s", shown(paths), means(now))
	if git {
		text += " There is a login for Git in it, so a script could push to main."
	}
	return text + " A login that can only deploy is better than your own."
}

// means says who can read an open login, as Deploy is set now.
func means(s settings.Settings) string {
	switch {
	case noSandbox():
		return "There is no sandbox on this system, so agents can open all logins that you can."
	case s.Sandbox == protocol.SandboxOff:
		return "The sandbox is off, so agents can open all logins that you can."
	case s.Permissions.Deploy == protocol.Ask:
		return "“Deploy or publish” is on Ask, so only a deploy command that you allowed in the chat can read it."
	case s.Permissions.Deploy == protocol.Allow && s.Permissions.Internet == protocol.Never:
		return "“Deploy or publish” is on Allow, so every command of the agent can read it."
	case s.Permissions.Deploy == protocol.Allow:
		return "“Deploy or publish” is on Allow, so every command of the agent can read it, and could send it away."
	}
	return "“Deploy or publish” is on Never, so it stays closed until you change that."
}

func (a App) changeLogins(add, remove []string) (settings.Settings, error) {
	var said []string
	now, err := a.Store.Change(func(s *settings.Settings) error {
		for _, path := range remove {
			path, err := s.RemoveLogin(path)
			if err != nil {
				return err
			}
			said = append(said, "Closed "+settings.Show(path))
		}
		for _, path := range add {
			if err := s.AddLogin(path); err != nil {
				return err
			}
			said = append(said, "Opened "+settings.Show(path))
		}
		return nil
	})
	if err != nil {
		return now, err
	}
	for _, line := range said {
		a.journal().Write("%s for deploying", line)
	}
	return now, nil
}

func (a App) showLogins(s settings.Settings) {
	fmt.Fprintln(a.Out, "What agents may read for deploying:")
	if len(s.Logins) == 0 {
		fmt.Fprintln(a.Out, "  nothing")
	}
	closed := map[string]error{}
	a.Store.OpenLogins(s, func(path string, why error) { closed[path] = why })
	for _, path := range s.Logins {
		line := settings.Show(path)
		if why := closed[path]; why != nil {
			line += fmt.Sprintf(" (stays closed: %v)", why)
		}
		fmt.Fprintf(a.Out, "  %s\n", line)
	}
	fmt.Fprintf(a.Out, "\n%s\n", means(s))
	if found := a.Store.Found(s); len(found) > 0 {
		if s.ChatLogins == protocol.Never {
			fmt.Fprintln(a.Out, "\nOther logins on this computer, which are closed:")
		} else {
			fmt.Fprintln(a.Out, "\nOther logins on this computer. An agent can ask for one of these in its chat, for one command each time:")
		}
		for _, one := range found {
			fmt.Fprintf(a.Out, "  %-50s %s\n", settings.Show(one.Path), one.Of)
		}
	}
	fmt.Fprintln(a.Out, "\nOpen one with: outpost logins --add <file or folder>")
}

// offer asks which logins agents may read, when none is open yet. Only what the person picks is opened. Without a terminal it says how to do it.
func (a App) offer(ctx context.Context, now settings.Settings) error {
	if noSandbox() || !now.NeedsLogins() || len(now.Logins) > 0 {
		return nil
	}
	ctx, done := context.WithTimeout(ctx, 10*time.Minute)
	defer done()
	if now.ChatLogins == protocol.Never {
		fmt.Fprintln(a.Out, "\nLogins are closed for agents, so a deploy that needs one fails until you open it.")
	} else {
		fmt.Fprintln(a.Out, "\nLogins are closed for agents. When a command needs one, you are asked in its chat each time. You can also open one here, for all deploys.")
	}
	opened, err := a.pick(ctx, now)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "Show or change the logins with: outpost logins")
	if opened {
		return a.poke()
	}
	return nil
}

func (a App) pick(ctx context.Context, now settings.Settings) (opened bool, err error) {
	for {
		found := a.Store.Found(now)
		if len(found) == 0 {
			return opened, nil
		}
		list := []string{}
		for _, one := range found {
			list = append(list, fmt.Sprintf("%s (%s)", settings.Show(one.Path), one.Of))
		}
		last := "None of these"
		if opened {
			last = "No more"
		}
		i, err := a.Terminal.Choose(ctx, fmt.Sprintf("Which login may agents read for deploying?\n%s A login that can only deploy is better than your own.", means(now)),
			append(list, last))
		if errors.Is(err, ask.ErrNobody) || err == nil && (i < 0 || i == len(found)) {
			return opened, nil
		}
		if err != nil {
			return opened, err
		}
		path, err := a.Store.Login(found[i].Path)
		if err != nil {
			return opened, err
		}
		if now, err = a.changeLogins([]string{path}, nil); err != nil {
			return opened, err
		}
		opened = true
		fmt.Fprintf(a.Out, "Agents can read %s for deploying.\n", settings.Show(path))
	}
}
