package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/ask"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

func (a App) logins(ctx context.Context, arguments []string) error {
	var add, remove []string
	var wanted string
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
		set.StringVar(&wanted, "product", "", "The name or id of the product. Otherwise it is the one of the folder you are in")
		set.Func("add", "A file or folder with a login that agents of the product may read for deploying, such as ~/.aws. You are asked first", into(&add))
		set.Func("remove", "One that they may not read any more", into(&remove))
	}); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(now.Products) == 0 {
		return errors.New("no product has a folder on this computer yet. Run \"ground-control add\" in the folder of one")
	}
	if len(add)+len(remove) == 0 {
		if wanted != "" {
			p, err := a.product(ctx, now, wanted)
			if err != nil {
				return err
			}
			now.Products = []settings.Product{p}
		}
		a.showLogins(now)
		return nil
	}
	product, err := a.product(ctx, now, wanted)
	if err != nil {
		return err
	}
	for i, path := range add {
		if add[i], err = a.Store.Login(path, now.Products); err != nil {
			return err
		}
	}
	if len(add) > 0 {
		yes, err := a.decide(ctx, ask.Question{Title: "Open for deploying?", Text: opening(now, product, add), Yes: "Open", No: "Cancel"})
		if err != nil {
			return err
		}
		if !yes {
			return errors.New("cancelled. Nothing was changed")
		}
	}
	if now, err = a.changeLogins(product, add, remove); err != nil {
		return err
	}
	a.showLogins(now)
	fmt.Fprintln(a.Out, "\nThis counts for agents that start from now on. Those that run keep what they had.")
	return a.poke()
}

// opening is what the person agrees to.
func opening(now settings.Settings, product settings.Product, paths []string) string {
	shown := make([]string, len(paths))
	git := false
	for i, path := range paths {
		shown[i] = settings.Show(path)
		git = git || settings.ForGit(path)
	}
	text := fmt.Sprintf("Agents of %s can then read %s. %s", product.Name, strings.Join(shown, ", "), means(now))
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
		return "Deploy is on Ask, so only a deploy command that you allowed in the chat can read it."
	case s.Permissions.Deploy == protocol.Allow && s.Permissions.Internet == protocol.Never:
		return "Deploy is on Allow, so every command of the agent can read it."
	case s.Permissions.Deploy == protocol.Allow:
		return "Deploy is on Allow, so every command of the agent can read it, and could send it away."
	}
	return "Deploy is on Never, so it stays closed until you change that."
}

func (a App) changeLogins(product settings.Product, add, remove []string) (settings.Settings, error) {
	var said []string
	now, err := a.Store.Change(func(s *settings.Settings) error {
		for _, path := range remove {
			path, err := s.RemoveLogin(product.ID, path)
			if err != nil {
				return err
			}
			said = append(said, "Closed "+settings.Show(path))
		}
		for _, path := range add {
			if err := s.AddLogin(product.ID, path); err != nil {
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
		a.journal().Write("%s for deploying, for agents of %s", line, product.Name)
	}
	return now, nil
}

func (a App) showLogins(s settings.Settings) {
	fmt.Fprintln(a.Out, "What agents may read for deploying:")
	for _, p := range s.Products {
		if len(p.Logins) == 0 {
			fmt.Fprintf(a.Out, "  %s: nothing\n", p.Name)
			continue
		}
		fmt.Fprintf(a.Out, "  %s:\n", p.Name)
		closed := map[string]error{}
		a.Store.OpenLogins(s, p.ID, func(path string, why error) { closed[path] = why })
		for _, path := range p.Logins {
			line := settings.Show(path)
			if why := closed[path]; why != nil {
				line += fmt.Sprintf(" (stays closed: %v)", why)
			}
			fmt.Fprintf(a.Out, "    %s\n", line)
		}
	}
	fmt.Fprintf(a.Out, "\n%s\n", means(s))
	p, here := s.At(a.Folder)
	if len(s.Products) == 1 {
		p, here = s.Products[0], true
	}
	if !here {
		return
	}
	if found := a.Store.Found(s, p.ID); len(found) > 0 {
		fmt.Fprintf(a.Out, "\nOther logins on this computer, which are closed for %s:\n", p.Name)
		for _, one := range found {
			fmt.Fprintf(a.Out, "  %-50s %s\n", settings.Show(one.Path), one.Of)
		}
	}
	fmt.Fprintln(a.Out, "\nOpen one with: ground-control logins --add <file or folder>")
}

// product finds one that has a folder here: the one that was named, the one of the folder that the command was typed in, the only one, or the one that
// the person picks.
func (a App) product(ctx context.Context, s settings.Settings, named string) (settings.Product, error) {
	if named == "" {
		if p, here := s.At(a.Folder); here {
			return p, nil
		}
	}
	all := make([]protocol.ProductThere, len(s.Products))
	for i, p := range s.Products {
		all[i] = protocol.ProductThere{ID: p.ID, Name: p.Name}
	}
	found, err := a.which(ctx, all, named, "Which product is this for?")
	if err != nil {
		return settings.Product{}, err
	}
	p, _ := s.Product(found.ID)
	return p, nil
}

// offer asks which logins agents may read, for each of these products that has none. Only what the person picks is opened. Without a terminal it
// says how to do it.
func (a App) offer(ctx context.Context, now settings.Settings, products []settings.Product) error {
	if noSandbox() || !now.NeedsLogins() {
		return nil
	}
	ctx, done := context.WithTimeout(ctx, 10*time.Minute)
	defer done()
	said, changed := false, false
	for _, p := range products {
		if len(p.Logins) > 0 {
			continue
		}
		if !said {
			said = true
			fmt.Fprintln(a.Out, "\nLogins are closed for agents, so a deploy that needs one fails until you open it.")
		}
		opened, err := a.pick(ctx, now, p)
		changed = changed || opened
		if err != nil {
			return err
		}
	}
	if !said {
		return nil
	}
	fmt.Fprintln(a.Out, "Show or change the logins with: ground-control logins")
	if changed {
		return a.poke()
	}
	return nil
}

func (a App) pick(ctx context.Context, now settings.Settings, p settings.Product) (opened bool, err error) {
	for {
		found := a.Store.Found(now, p.ID)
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
		i, err := a.Terminal.Choose(ctx, fmt.Sprintf("Which login may agents of %s read for deploying?\n%s A login that can only deploy is better than your own.", p.Name, means(now)),
			append(list, last))
		if errors.Is(err, ask.ErrNobody) || err == nil && (i < 0 || i == len(found)) {
			return opened, nil
		}
		if err != nil {
			return opened, err
		}
		path, err := a.Store.Login(found[i].Path, now.Products)
		if err != nil {
			return opened, err
		}
		if now, err = a.changeLogins(p, []string{path}, nil); err != nil {
			return opened, err
		}
		opened = true
		fmt.Fprintf(a.Out, "Agents of %s can read %s for deploying.\n", p.Name, settings.Show(path))
	}
}
