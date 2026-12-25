package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func (a App) where() control.Folders {
	return control.Folders{Store: a.Store, Programs: a.programs(), Repositories: a.Repositories, Together: a.Together}
}

var errNoTerminal = errors.New("only a person can answer this. Run it yourself in a terminal")

// ---- connect

// connect asks in the terminal what Outpost asks on the desktop: whether this computer is connected to a product, who can use it, and where its folder is.
func (a App) connect(ctx context.Context, arguments []string) error {
	if _, err := a.flags("connect", arguments, nil); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if errors.Is(err, local.ErrNotRunning) {
		return errors.New("Outpost isn't running. Start it with: outpost start")
	}
	if err != nil {
		return err
	}
	if len(said.State.Open) == 0 {
		fmt.Fprintf(a.Out, "%s\n\nNothing waits for you. To connect this computer to another product, open Outposts in its settings in CloudReady.\n", folderLine(said.State.Settings))
		return nil
	}
	for _, j := range said.State.Open {
		if err := a.join(ctx, said.State.Settings, j); err != nil {
			return err
		}
	}
	return nil
}

func (a App) join(ctx context.Context, s settings.Settings, j control.Joining) error {
	q, others := j.Question(s, noSandbox())
	answer, err := a.Terminal.Ask(ctx, q)
	switch {
	case errors.Is(err, ask.ErrNobody):
		return errNoTerminal
	case err != nil:
		return err
	case answer == ask.None:
		return errors.New("not answered. The question stays open")
	case answer == ask.No && !j.Connected:
		said, err := local.Ask(a.Store.Socket(), local.Leave, j.Product, false)
		if err == nil && said.Failed != "" {
			err = errors.New(said.Failed)
		}
		if err == nil {
			fmt.Fprintf(a.Out, "This computer isn't connected to %s.\n", j.Name)
		}
		return err
	case answer != ask.Yes:
		others = false
	}
	yes, undo := control.Agreed{About: j, Others: others}, func() {}
	if !j.Connected || others && !j.Folder {
		var place control.Place
		if place, undo, err = a.asksFolder(ctx, s, j.Product, j.Name, true); err != nil {
			return err
		}
		if place.Path == "" {
			return errors.New("no folder was chosen, so nothing changed. The question stays open")
		}
		yes.Folder = place.Path
	}
	said, err := local.Agree(a.Store.Socket(), yes)
	if err == nil && said.Failed != "" {
		err = errors.New(said.Failed)
	}
	if err != nil {
		undo()
		return err
	}
	fmt.Fprintln(a.Out, "\n"+folderLine(said.State.Settings))
	return nil
}

// asksFolder asks in the terminal for the folder of a product, and makes a new one. It gives an empty Place when none was chosen.
func (a App) asksFolder(ctx context.Context, s settings.Settings, id, name string, alone bool) (control.Place, func(), error) {
	f := a.where()
	list := f.Suggest(ctx, s, id, name, alone)
	var trouble error
	for {
		title := fmt.Sprintf("Where are the projects of %s?\nIts agents see only this folder. No other product can be in it.", name)
		if noSandbox() {
			title = fmt.Sprintf("Where are the projects of %s?\nIts agents work in this folder. Without a sandbox, they can open whatever you can.", name)
		} else if s.Sandbox == protocol.SandboxOff {
			title = fmt.Sprintf("Where are the projects of %s?\nIts agents start in this folder. Without the sandbox, they can open whatever you can.", name)
		}
		for i, one := range list {
			title += fmt.Sprintf("\n  %d  %s\n     %s", i+1, settings.Show(one.Path), one.Says)
		}
		if trouble != nil {
			title += "\n\n" + control.Sentence(trouble)
		}
		var chosen string
		prompt := "Type the path of a folder, or \"later\": "
		if len(list) > 0 {
			prompt = "Type a number, the path of another folder, or \"later\": "
		}
		err := a.Terminal.Line(ctx, title, prompt, func(said string) bool { chosen = said; return said != "" })
		if errors.Is(err, ask.ErrNobody) {
			return control.Place{}, nil, errNoTerminal
		}
		if err != nil || chosen == "" || strings.EqualFold(chosen, "later") {
			return control.Place{}, nil, err
		}
		place, known := control.Place{}, false
		for i, one := range list {
			if chosen == fmt.Sprint(i+1) {
				place, known = one, true
			}
		}
		if !known {
			place, trouble = f.At(ctx, s, id, name, settings.Typed(a.Folder, chosen), alone)
			if trouble != nil {
				continue
			}
		}
		undo, err := f.Make(place)
		if err == nil {
			return place, undo, nil
		}
		trouble = err
	}
}

// ---- folder

// folder changes the one of a product, or the one that several products share. Without a path it says which there are.
func (a App) folder(ctx context.Context, arguments []string) error {
	var wanted *string // it can come before the flags or after them
	if len(arguments) > 0 && !strings.HasPrefix(arguments[0], "-") {
		wanted, arguments = &arguments[0], arguments[1:]
	} else if n := len(arguments); n > 2 && !strings.HasPrefix(arguments[n-1], "-") {
		wanted, arguments = &arguments[n-1], arguments[:n-1]
	}
	var named string
	if _, err := a.flags("folder", arguments, func(set *flag.FlagSet) {
		set.StringVar(&named, "product", "", "The product that it is for, by its name. It can be left out when there is only one")
	}); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if wanted == nil {
		fmt.Fprintln(a.Out, folderLine(now))
		return nil
	}
	if *wanted == "" {
		return errors.New("the path is missing")
	}
	product, err := productOf(now, named)
	if err != nil {
		return err
	}
	f, place, whose, whom := a.where(), control.Place{}, "", "Agents"
	path := settings.Typed(a.Folder, *wanted)
	if product != nil {
		whose, whom = product.Name, "Agents of "+product.Name
		place, err = f.At(ctx, now, product.ID, product.Name, path, product.Others == protocol.Yes)
	} else {
		own := now
		own.Products = slices.DeleteFunc(slices.Clone(now.Products), func(p settings.Product) bool { return p.Folder == "" })
		place, err = f.At(ctx, own, "", "your other products", path, true)
	}
	if err != nil {
		return err
	}
	if before := now.CommonFolder; product != nil && product.Folder == place.Path || product == nil && before == place.Path {
		fmt.Fprintf(a.Out, "%s work in %s already. %s\n", whom, settings.Show(place.Path), place.Says)
		return nil
	}
	// An agent can have run this, with a folder that the person didn't ask for
	yes, err := a.decide(ctx, control.FolderQuestion(now, whose, place.Path, noSandbox()))
	if err != nil {
		return err
	}
	if !yes {
		return errors.New("cancelled. The folder wasn't changed")
	}
	return a.give(product, place, whom)
}

// give stores a folder that the person agreed to, and tells Outpost.
func (a App) give(product *settings.Product, place control.Place, whom string) error {
	if _, err := a.Store.Change(func(s *settings.Settings) error {
		if product == nil {
			s.CommonFolder = place.Path
			return nil
		}
		return a.where().Give(s, product.ID, place.Path)
	}); err != nil {
		return err
	}
	a.journal().Write("%s work in %s from now on", whom, settings.Show(place.Path))
	fmt.Fprintf(a.Out, "%s work in %s. %s\nAgents of others that run in the folder of before stop.\n",
		whom, settings.Show(place.Path), place.Says)
	return a.changed()
}

// productOf gives the product with a name, the only one that there is, or nil for all that share a folder.
func productOf(s settings.Settings, name string) (*settings.Product, error) {
	var found []*settings.Product
	var names []string
	for i, p := range s.Products {
		names = append(names, p.Name)
		if name == p.ID || name != "" && strings.EqualFold(name, p.Name) || name == "" && len(s.Products) == 1 {
			found = append(found, &s.Products[i])
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return nil, fmt.Errorf("there are %d products with the name %s. Choose one with: outpost folders", len(found), name)
	case name != "":
		return nil, fmt.Errorf("this computer isn't connected to a product %q. There are: %s", name, strings.Join(names, ", "))
	case len(s.Products) > 0 && len(s.Common()) == 0:
		return nil, fmt.Errorf("say for which product: outpost folder --product <name> <path>. There are: %s", strings.Join(names, ", "))
	}
	return nil, nil
}

// ---- folders

// folders shows the folder of each product. In a terminal, the person can choose others there.
func (a App) folders(ctx context.Context, arguments []string) error {
	if _, err := a.flags("folders", arguments, nil); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		now, err := a.Store.Load()
		if err != nil {
			return err
		}
		if len(now.Products) == 0 {
			fmt.Fprintln(a.Out, folderLine(now))
			return nil
		}
		title := a.shared(now)
		lines := []string{}
		for _, p := range now.Products {
			lines = append(lines, p.Name+": "+a.about(now, p))
		}
		there, others, err := a.movesThere()
		if err != nil {
			return err
		}
		lines = append(lines, others...)
		chosen, err := a.Terminal.Choose(ctx, title+"Whose folder do you want to choose?", append(lines, "Later"))
		if errors.Is(err, ask.ErrNobody) { // such as when an agent runs it
			fmt.Fprintf(a.Out, "%s%s\n\nTo choose another folder, run this yourself in a terminal: outpost folders\n", title, strings.Join(lines, "\n"))
			return nil
		}
		if err != nil || chosen < 0 || chosen == len(lines) {
			return err
		}
		if chosen >= len(now.Products) {
			if err := a.moveBack(ctx, there[chosen-len(now.Products)]); err != nil {
				return err
			}
			continue
		}
		p := now.Products[chosen]
		place, undo, err := a.asksFolder(ctx, now, p.ID, p.Name, p.Others == protocol.Yes)
		if err != nil {
			return err
		}
		if place.Path == "" {
			continue
		}
		given, closed, err := a.comesAlong(ctx, p, place)
		if closed || err != nil {
			undo()
		}
		if err != nil {
			return err
		}
		if given || closed || place.Path == p.Folder {
			continue
		}
		if err := a.give(&p, place, "Agents of "+p.Name); err != nil {
			undo()
			return err
		}
	}
}

// shared says that products are in one folder, and what could be better, or nothing.
func (a App) shared(s settings.Settings) string {
	common := s.Common()
	if len(common) == 0 {
		return ""
	}
	if len(common) == 1 {
		return fmt.Sprintf("%s is in %s, which isn't only for it yet. With a folder of its own, others can use it.\n\n", common[0].Name, settings.Show(s.CommonFolder))
	}
	return fmt.Sprintf("%d products are in %s\nYour own agents go on like that. Give a product a folder of its own, so that its agents see nothing else and others can use it.\n\n",
		len(common), settings.Show(s.CommonFolder))
}

// about is the folder of a product, or where its agents worked last in the folder of all.
func (a App) about(s settings.Settings, p settings.Product) string {
	if p.Folder != "" {
		if s.Alone(p.ID) {
			return settings.Show(p.Folder) + ", only this product"
		}
		return settings.Show(p.Folder)
	}
	at, err := filepath.Rel(s.CommonFolder, a.where().Worked(s, p.ID))
	if err != nil || at == "." || !filepath.IsLocal(at) {
		return "in " + settings.Show(s.CommonFolder)
	}
	return "worked last in " + at
}

// folderLine says which folders there are, or how to choose one.
func folderLine(s settings.Settings) string {
	folder := func(path string) string {
		if path == "" {
			return "no folder yet"
		}
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			return settings.Show(path) + " (it isn't there any more)"
		}
		return settings.Show(path)
	}
	if len(s.Products) == 0 {
		if s.CommonFolder == "" {
			return "This computer isn't connected to a product yet. Open Outposts in the settings of one in CloudReady."
		}
		return "Folder: " + folder(s.CommonFolder)
	}
	lines := []string{"Products:"}
	for _, p := range s.Products {
		where, _ := s.FolderOf(p.ID)
		who := "only for you"
		if p.Others == protocol.Yes {
			who = "also for others"
		}
		lines = append(lines, fmt.Sprintf("  %s: %s, %s", p.Name, folder(where), who))
	}
	if n := len(s.Common()); n > 1 {
		lines = append(lines, fmt.Sprintf("%d of them share %s. Give each a folder of its own with: outpost folders", n, settings.Show(s.CommonFolder)))
	}
	return strings.Join(lines, "\n")
}
