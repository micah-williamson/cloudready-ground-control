package moves

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// Product is one whose projects can be in the folder that is looked through.
type Product struct {
	ID, Name string
	// Worked are the full paths where its agents worked. Agents have a say in that, so it only chooses what the person sees and can change.
	Worked []string
}

// Plan is what could come along when a product gets another folder.
type Plan struct {
	Product Product
	From    string // where the projects are, as a full path without links
	To      string // the new folder, which is there already
	// Projects can move. Those that are surely of the product are first, and are chosen.
	Projects []Project
	// Stay are those that can't move, and why.
	Stay []Stays
	// Cant is why nothing at all can move, as a sentence, or empty.
	Cant string
}

// Project is a repository with all of its worktrees, or a folder that is in none.
type Project struct {
	// ID is where it is below From, which is also what it is called.
	ID string `json:"id"`
	// Folders are all that move with it, as full paths. None is in another.
	Folders   []string `json:"folders"`
	Worktrees int      `json:"worktrees"`
	// Of are the names of the products that it seems to belong to. With none, or with several, nobody is sure.
	Of     []string `json:"of"`
	Chosen bool     `json:"chosen"`
}

// Stays is a project that can't move.
type Stays struct {
	Name string `json:"name"`
	Why  string `json:"why"` // the rest of a sentence, such as "its repository isn't in ~/dev"
}

// About says in a few words what comes along with it, and whose it is when that isn't the product.
func (p Project) About() string {
	var all []string
	if p.Worktrees > 0 {
		all = append(all, "with "+number(p.Worktrees, "worktree"))
	}
	switch {
	case len(p.Of) == 0:
		all = append(all, "not sure whose this is")
	case !p.Chosen:
		all = append(all, "seems to belong to "+some(p.Of))
	}
	text := strings.Join(all, ", ")
	if text == "" || p.Chosen {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func number(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// group is what has to move together.
type group struct {
	tops   []string // the outermost folders
	places []repositories.Place
	bare   []string
	cant   string
}

// Look finds what could move from one folder into another. Both have to be full paths without links. `others` are the other products that work in `from`.
func Look(ctx context.Context, from, to string, product Product, others []Product) (Plan, error) {
	plan := Plan{Product: product, From: from, To: to}
	found, err := repositories.Find(ctx, from)
	if err != nil {
		return plan, err
	}
	groups, loose, err := together(found, to)
	if err != nil {
		return plan, err
	}
	for _, g := range groups {
		id := g.name(from)
		if g.cant != "" {
			plan.Stay = append(plan.Stay, Stays{id, g.cant})
			continue
		}
		p := Project{ID: id, Folders: g.tops}
		for _, one := range g.places {
			if one.Worktree {
				p.Worktrees++
			}
		}
		plan.Projects = append(plan.Projects, p)
	}
	for _, path := range loose {
		plan.Projects = append(plan.Projects, Project{ID: below(from, path), Folders: []string{path}})
	}
	all := append([]Product{product}, others...)
	for i := range plan.Projects {
		p := &plan.Projects[i]
		p.Of, p.Chosen = whose(*p, all)
	}
	slices.SortStableFunc(plan.Projects, func(a, b Project) int {
		if a.Chosen != b.Chosen {
			if a.Chosen {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
	})
	if len(plan.Projects) > 0 {
		if here, err := disk(from); err != nil {
			return plan, err
		} else if there, err := disk(to); err != nil {
			return plan, err
		} else if here != there {
			plan.Cant = fmt.Sprintf("%s is on another disk than %s. Outpost only moves projects on the same disk. Move them yourself, or choose a folder there.", show(to), show(from))
		}
	}
	return plan, nil
}

// whose says which products a project seems to belong to, and whether it is surely the first of them. Where agents worked counts more than a name.
func whose(p Project, all []Product) (names []string, first bool) {
	claims := func(is func(Product) bool) bool {
		for i, one := range all {
			if is(one) {
				names, first = append(names, one.Name), i == 0
			}
		}
		first = first && len(names) == 1
		return len(names) > 0
	}
	if !claims(func(one Product) bool {
		return slices.ContainsFunc(one.Worked, func(at string) bool {
			return slices.ContainsFunc(p.Folders, func(folder string) bool { return holds(folder, at) })
		})
	}) {
		claims(func(one Product) bool { return plain(one.Name) != "" && plain(one.Name) == plain(filepath.Base(p.ID)) })
	}
	return names, first
}

// plain is what counts when a folder is compared with a product: its letters and digits.
func plain(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}

// together puts the repositories in a folder into groups that belong together, and gives the folders at the top of it that are in none, without hidden ones.
// What is in `to`, or around it, isn't among them.
func together(found repositories.Found, to string) (groups []*group, loose []string, err error) {
	items := slices.Clone(found.Bare)
	for _, p := range found.Places {
		items = append(items, p.Path)
	}
	slices.Sort(items)
	of := map[string]*group{} // by the outermost folder
	top := func(path string) string {
		for _, one := range items { // an outer one comes before those in it
			if holds(one, path) {
				return one
			}
		}
		return ""
	}
	join := func(a, b *group) {
		if a == b {
			return
		}
		a.tops, a.places, a.bare, a.cant = append(a.tops, b.tops...), append(a.places, b.places...), append(a.bare, b.bare...), cmp.Or(a.cant, b.cant)
		for _, one := range b.tops {
			of[one] = a
		}
	}
	for _, path := range items {
		if top(path) == path && of[path] == nil {
			of[path] = &group{tops: []string{path}}
		}
	}
	for _, b := range found.Bare {
		g := of[top(b)]
		g.bare = append(g.bare, b)
	}
	for _, p := range found.Places {
		g := of[top(p.Path)]
		g.places = append(g.places, p)
		if p.Broken != nil && top(p.Path) == p.Path {
			g.cant = "Git can’t use it as it is"
		}
	}
	for _, p := range found.Places {
		if p.Broken != nil || p.Common == p.Git {
			continue
		}
		g := of[top(p.Path)]
		i := slices.IndexFunc(found.Places, func(one repositories.Place) bool { return !one.Worktree && one.Broken == nil && one.Git == p.Common })
		switch {
		case i >= 0:
			join(of[top(found.Places[i].Path)], g)
		case slices.Contains(found.Bare, p.Common):
			join(of[top(p.Common)], g)
		default:
			g.cant = "its repository isn’t in " + show(found.Folder)
		}
	}
	there := func(path string) bool { return holds(to, path) && !holds(to, found.Folder) } // it is in the new folder already
	for _, path := range items {
		g := of[path]
		if g == nil || slices.Contains(groups, g) {
			continue
		}
		if slices.ContainsFunc(g.tops, func(one string) bool { return holds(one, to) || one == found.Folder }) {
			return nil, nil, nil // the new folder is a project, or in one, or all of the folder is one project
		}
		if slices.ContainsFunc(g.tops, there) {
			continue
		}
		slices.Sort(g.tops)
		groups = append(groups, g)
	}
	entries, err := os.ReadDir(found.Folder)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		path := filepath.Join(found.Folder, e.Name())
		if e.Type()&fs.ModeType != fs.ModeDir || strings.HasPrefix(e.Name(), ".") || holds(path, to) || there(path) ||
			slices.ContainsFunc(items, func(one string) bool { return holds(path, one) }) {
			continue
		}
		loose = append(loose, path)
	}
	return groups, loose, nil
}

// name is what a group is called: its repository, or the first one of several.
func (g *group) name(from string) string {
	for _, p := range g.places {
		if !p.Worktree && slices.Contains(g.tops, p.Path) {
			return below(from, p.Path)
		}
	}
	for _, b := range g.bare {
		if slices.Contains(g.tops, b) {
			return below(from, b)
		}
	}
	return below(from, g.tops[0])
}

func below(folder, path string) string {
	rel, err := filepath.Rel(folder, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}
