package control

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Folders finds and checks the folder of a product. It never moves, copies or deletes a file of a project: all that it makes is a new, empty folder. What
// moves projects is in moves.go.
type Folders struct {
	Store settings.Store
	// Programs are those that run outside of the sandbox. A folder with one of them in it can't be chosen.
	Programs []string
	// Repositories gives the repositories in a folder, as full paths, or why the folder can't be used. Without it, none are looked for.
	Repositories func(ctx context.Context, folder string) ([]string, error)
	// Together gives the folders of the repository that a path in `folder` is in: its own, and that of each of its worktrees there. It only reads, and
	// starts nothing. Without it, a project is only taken for what it is when it is in no repository.
	Together func(ctx context.Context, folder, path string) ([]string, error)
}

// Place is a folder that a product can have.
type Place struct {
	Path string // in full, without links
	New  bool   // it isn't there yet, and Make makes it
	// Says is what is in it, in a sentence.
	Says string
}

// At looks at a folder that somebody chose for a product. `alone` is for a product that can't share: a new one, or one that others use.
func (f Folders) At(ctx context.Context, s settings.Settings, id, name, path string, alone bool) (Place, error) {
	full, err := f.Store.Usable(path, f.Programs...)
	if err == nil {
		err = s.InTheWay(id, name, full, alone, f.worked())
	}
	if err != nil {
		return Place{}, err
	}
	says, err := f.says(ctx, full)
	return Place{Path: full, Says: says}, err
}

// says is how many repositories are in a folder. One with too many of them is refused here, and not at the first chat.
func (f Folders) says(ctx context.Context, folder string) (string, error) {
	if f.Repositories == nil {
		return "", nil
	}
	all, err := f.Repositories(ctx, folder)
	switch {
	case err != nil:
		return "", err
	case len(all) == 0:
		return "There is no Git repository in it.", nil
	case len(all) == 1:
		return "There is 1 Git repository in it.", nil
	}
	return fmt.Sprintf("There are %d Git repositories in it.", len(all)), nil
}

// worked is where the agents of each product worked last. Agents have a say in that, so it only keeps a folder from being suggested or taken, and opens none.
func (f Folders) worked() func(product string) string {
	known, _ := recallProjects(f.Store.Projects())
	return known.of
}

// Worked is where the agents of a product in the folder of all worked last, or empty.
func (f Folders) Worked(s settings.Settings, id string) string {
	if found, err := within(s.CommonFolder, f.worked()(id)); s.CommonFolder != "" && err == nil {
		return found
	}
	return ""
}

// Suggest gives the folders to offer for a product, the best one first: one that is there and surely of this product, and a new one.
func (f Folders) Suggest(ctx context.Context, s settings.Settings, id, name string, alone bool) (list []Place) {
	add := func(path string) {
		if p, err := f.At(ctx, s, id, name, path, alone); err == nil && !slices.ContainsFunc(list, func(one Place) bool { return one.Path == p.Path }) {
			list = append(list, p)
		}
	}
	if p := s.Product(id); p != nil && p.Folder != "" {
		add(p.Folder)
	}
	if before := s.Before(id); before != "" {
		add(before)
	}
	if s.CommonFolder != "" {
		if s.Unused(id) {
			add(s.CommonFolder)
		}
		if own := f.own(ctx, s, id); own != "" && len(list) == 0 {
			add(own)
		}
	}
	if fresh, err := f.fresh(s, id, name); err == nil {
		list = append(list, fresh)
	}
	return list
}

// own is the project that the agents of a product worked in last, when all that belongs to it is in one folder. A repository with worktrees beside it has no
// such folder, and what it isn't sure of it doesn't give.
func (f Folders) own(ctx context.Context, s settings.Settings, id string) string {
	at := f.Worked(s, id)
	if at == "" || at == s.CommonFolder {
		return ""
	}
	if f.Together == nil {
		return at
	}
	all, err := f.Together(ctx, s.CommonFolder, at)
	if err != nil {
		return ""
	}
	if len(all) == 0 { // it is in no repository
		return at
	}
	top := slices.MinFunc(all, func(a, b string) int { return cmp.Compare(len(a), len(b)) })
	for _, one := range all {
		if _, err := within(top, one); err != nil {
			return ""
		}
	}
	return top
}

// fresh is a new folder in ~/products. When there is something with that name already, it gets a number.
func (f Folders) fresh(s settings.Settings, id, name string) (Place, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Place{}, err
	}
	base := filepath.Join(home, "products", folderName(name))
	for n := 1; n < 100; n++ {
		path := base
		if n > 1 {
			path = fmt.Sprintf("%s-%d", base, n)
		}
		all, err := os.ReadDir(path)
		if err == nil && len(all) > 0 || err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		full, failed := f.Store.New(path, f.Programs...)
		if failed != nil {
			return Place{}, failed
		}
		if s.InTheWay(id, name, full, true, f.worked()) != nil { // such as the empty one of another product with that name
			continue
		}
		return Place{Path: full, New: err != nil, Says: "New and empty. An agent can clone the repository into it."}, nil
	}
	return Place{}, errors.New("there is no free name for a new folder")
}

// folderName is what the new folder of a product is called. A name comes from CloudReady, so only letters, digits and dashes of it are left.
func folderName(product string) string {
	words := strings.FieldsFunc(strings.ToLower(product), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	name := []rune(strings.Join(words, "-"))
	if len(name) > 40 {
		name = name[:40]
	}
	text := strings.Trim(string(name), "-")
	switch device := strings.TrimRight(text, "0123456789"); { // Windows has no folders with these names
	case text == "":
		return "product"
	case slices.Contains([]string{"con", "prn", "aux", "nul"}, text), (device == "com" || device == "lpt") && len(text) == 4:
		return text + "-product"
	}
	return text
}

// Make makes the folder of a new place, and gives how to take that back when it isn't used after all.
func (f Folders) Make(p Place) (undo func(), err error) {
	if !p.New {
		return func() {}, nil
	}
	var made []string // the innermost first
	undo = func() {
		for _, path := range made {
			os.Remove(path) // only when it is empty
		}
	}
	for path := p.Path; ; path = filepath.Dir(path) {
		if _, err := os.Stat(path); err == nil || filepath.Dir(path) == path {
			break
		}
		made = append(made, path)
	}
	if err := os.MkdirAll(p.Path, 0o755); err != nil {
		undo()
		return nil, err
	}
	if real, err := f.Store.Usable(p.Path, f.Programs...); err != nil || real != p.Path { // it can have become a link meanwhile
		undo()
		return nil, cmp.Or(err, fmt.Errorf("%s leads somewhere else now", settings.Show(p.Path)))
	}
	return undo, nil
}

// PlaceQuestion asks for the folder of a product: this one, another one, or not now. `trouble` says why the one that was chosen before can't be used.
func PlaceQuestion(s settings.Settings, name string, p Place, trouble error, noSandbox bool) ask.Question {
	text := "Its agents see only this folder. No other product can be in it."
	if noSandbox {
		text = "Its agents work in this folder. Without a sandbox, they can open whatever you can."
	} else if s.Sandbox == protocol.SandboxOff {
		text = "Its agents start in this folder. Without the sandbox, they can open whatever you can."
	}
	folder := &ask.Folder{Text: text, Path: settings.Show(p.Path), Says: strings.TrimSpace(p.Says + opened(s, p.Path, noSandbox))}
	if trouble != nil {
		folder.Wrong = Sentence(trouble)
		text += "\n\n" + folder.Wrong
	}
	text += "\n\n" + folder.Path
	if folder.Says != "" {
		text += "\n" + folder.Says
	}
	return ask.Question{Title: fmt.Sprintf("Where are the projects of %s?", name), Text: text, Folder: folder,
		Yes: "Use this folder", Other: "Choose another folder", No: "Later"}
}

// opened warns of logins in a folder.
func opened(s settings.Settings, folder string, noSandbox bool) string {
	if noSandbox || s.Sandbox == protocol.SandboxOff {
		return ""
	}
	var in []string
	for _, login := range s.LoginsIn(folder) {
		in = append(in, settings.Show(login))
	}
	if len(in) == 0 {
		return ""
	}
	return fmt.Sprintf(" Logins that you opened for deploying are in it, so agents can read them at any time: %s.", strings.Join(in, ", "))
}

// Sentence is an error as people read it.
func Sentence(err error) string {
	all := []rune(err.Error())
	return string(unicode.ToUpper(all[0])) + string(all[1:]) + "."
}

// FolderQuestion is what the person agrees to when a command changes a folder. It says what agents can open then. `whose` is the product, or empty for the
// folder of all.
func FolderQuestion(now settings.Settings, whose, folder string, noSandbox bool) ask.Question {
	text := fmt.Sprintf("Agents for all of your products can then open everything in %s, including keys in files such as .env.", settings.Show(folder))
	if whose != "" {
		text = fmt.Sprintf("Agents of %s can then open everything in %s, including keys in files such as .env.", whose, settings.Show(folder))
	}
	switch {
	case noSandbox:
		text += " There is no sandbox on this system, so they can open whatever you can."
	case now.Sandbox == protocol.SandboxOff:
		text += " The sandbox is off, so they can open whatever you can."
	}
	return ask.Question{Title: "Change the folder?", Text: text + opened(now, folder, noSandbox), Yes: "Change", No: "Cancel"}
}

// Picker is the folder question of the system, which starts at `from`. `prompt` says what the folder is for. It gives nothing when the person closed it, or
// when the system has none and it said how to choose the folder instead.
type Picker func(ctx context.Context, prompt, from string) (string, error)

func (c *Control) folders() Folders {
	return Folders{Store: c.config.Store, Programs: c.config.Programs, Repositories: c.config.Repositories, Together: c.config.Together}
}

// asksFolder asks for the folder of a product until one is agreed to, and makes that when it is new. It gives nothing when the person said "Later", closed it,
// or when ctx ended.
func (c *Control) asksFolder(ctx context.Context, id, name string, alone bool) (folder string, undo func()) {
	f := c.folders()
	list := f.Suggest(ctx, c.now(), id, name, alone)
	if len(list) == 0 {
		c.log("There is no folder to suggest for %s. Run \"outpost folders\"", name)
		return "", nil
	}
	place, trouble := list[0], error(nil)
	for ctx.Err() == nil {
		answer, err := c.config.Desktop.Ask(ctx, PlaceQuestion(c.now(), name, place, trouble, c.config.NoSandbox))
		if err != nil && ctx.Err() == nil {
			c.log("The question can't be shown on the desktop: %v. Run \"outpost folders\"", err)
		}
		switch {
		case err == nil && answer == ask.Yes:
			if undo, trouble = f.Make(place); trouble == nil {
				return place.Path, undo
			}
		case err == nil && answer == ask.Other && c.config.Pick != nil:
			from := place.Path
			for _, err := os.Stat(from); err != nil && filepath.Dir(from) != from; _, err = os.Stat(from) {
				from = filepath.Dir(from)
			}
			chosen, err := c.config.Pick(ctx, fmt.Sprintf("Choose the folder of %s", name), from)
			if err != nil {
				c.log("The folder can't be asked for here: %v. Run \"outpost folders\"", err)
				return "", nil
			}
			if chosen == "" {
				trouble = nil
				continue
			}
			found, err := f.At(ctx, c.now(), id, name, chosen, alone)
			if trouble = err; err == nil {
				place = found
			}
		default:
			return "", nil
		}
	}
	return "", nil
}

// ChooseFolder lets the person choose the folder of a product, from the menu, or with an empty id the folder of all while nobody knows the products. While
// something is being asked for already, it does nothing.
func (c *Control) ChooseFolder(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.settings.Product(id)
	if p == nil && id == "" && len(c.settings.Products) == 0 {
		p = &settings.Product{Name: "all your products"}
	}
	if c.ending || c.choosing || p == nil {
		return
	}
	c.choosing = true
	name, alone := p.Name, p.Others == protocol.Yes
	c.working.Go(func() {
		defer func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.choosing = false
		}()
		ctx := ask.Pressed(c.life)
		folder, undo := c.asksFolder(ctx, id, name, alone)
		if folder == "" {
			return
		}
		given, closed := c.comesAlong(ctx, id, folder)
		if closed {
			undo()
		}
		if given || closed {
			return
		}
		err := c.Change(fmt.Sprintf("%s has the folder %s", name, settings.Show(folder)), func(s *settings.Settings) error {
			return c.folders().Give(s, id, folder)
		})
		if err != nil { // it is in the log
			undo()
		}
	})
}

// Give makes a folder that was checked the one of a product that is there. It looks again whether it still can be, because the settings can have changed.
func (f Folders) Give(s *settings.Settings, id, folder string) error {
	p := s.Product(id)
	if id == "" && len(s.Products) == 0 {
		s.CommonFolder = folder
		return nil
	}
	if p == nil {
		return errors.New("this computer isn't connected to that product any more")
	}
	if err := s.InTheWay(id, p.Name, folder, p.Others == protocol.Yes, f.worked()); err != nil {
		return err
	}
	s.Give(id, p.Name, folder)
	return nil
}
