package moves

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// longest is how long all of the looking can take.
const longest = 5 * time.Minute

// use is a program that has something open.
type use struct{ name, path string }

// check looks for all that is in the way of a move, and fills in what the record needs for it. It changes nothing.
func check(ctx context.Context, r *Record) error {
	ctx, done := context.WithTimeoutCause(ctx, longest, errors.New("looking through the projects took too long. Move fewer at once"))
	defer done()
	var reasons []string
	say := func(text string, values ...any) {
		if text = protocol.Line(fmt.Sprintf(text, values...), 600); !slices.Contains(reasons, text) {
			reasons = append(reasons, text)
		}
	}
	for i := range r.Folders {
		if why := r.place(&r.Folders[i]); why != "" {
			say("%s", why)
		}
	}
	if len(reasons) > 0 { // the rest would only say the same in other words
		return &InTheWay{reasons}
	}
	using, err := programs(ctx)
	if err != nil {
		return fmt.Errorf("Outpost can't see which programs have files open: %w", err)
	}
	in := map[string][]string{} // the programs in each folder
	for _, u := range using {
		if f := r.folder(u.path); f != "" {
			in[f] = append(in[f], u.name)
		}
	}
	for _, f := range r.Folders {
		if names := in[f.Path]; len(names) > 0 {
			slices.Sort(names)
			say("%s is open in %s. Close it there first.", some(names), f.Path)
		}
	}
	for _, m := range mounts() {
		if f := r.folder(m); f != "" {
			say("Another disk or folder is mounted in %s, at %s.", f, show(m))
		}
	}
	if err := r.git(ctx, say); err != nil {
		return err
	}
	links, err := r.links(ctx)
	if err != nil {
		return err
	}
	for _, l := range links {
		say("The link %s leads to %s, and would lead nowhere after that. Take it away first, or choose fewer or more projects.", show(l.From), show(l.To))
	}
	const most = 8
	if n := len(reasons); n > most {
		reasons = append(reasons[:most-1:most-1], fmt.Sprintf("There are %d more things in the way.", n-most+1))
	}
	if len(reasons) > 0 {
		return &InTheWay{reasons}
	}
	return nil
}

// folder gives the one of r.Folders that a path is in, or nothing.
func (r *Record) folder(path string) string {
	for _, f := range r.Folders {
		if holds(filepath.Join(r.From, f.Path), path) {
			return f.Path
		}
	}
	return ""
}

// place looks at one folder, and at its new place.
func (r *Record) place(f *Folder) string {
	from, to := filepath.Join(r.From, f.Path), filepath.Join(r.To, f.Path)
	info, err := os.Lstat(from)
	if err != nil || !info.IsDir() {
		return fmt.Sprintf("%s isn’t there any more.", show(from))
	}
	if real, err := filepath.EvalSymlinks(from); err != nil || real != from {
		return fmt.Sprintf("%s leads somewhere else now.", show(from))
	}
	if f.Is, err = identity(from); err != nil {
		return fmt.Sprintf("%s can’t be read: %v.", show(from), err)
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("There is something in %s already.", show(to))
	}
	// What is there of the way to it
	above := filepath.Dir(to)
	for ; ; above = filepath.Dir(above) {
		if above == filepath.Dir(above) {
			return fmt.Sprintf("%s isn’t there.", show(r.To))
		}
		if info, err = os.Stat(above); err == nil {
			break
		}
		if !slices.Contains(r.Made, above) {
			r.Made = append(r.Made, above)
			slices.Sort(r.Made) // an outer one comes before those in it
		}
	}
	if real, err := filepath.EvalSymlinks(above); err != nil || real != above || !info.IsDir() {
		return fmt.Sprintf("%s isn’t a folder, or leads somewhere else.", show(above))
	}
	here, err := disk(from)
	there, failed := disk(above)
	if err != nil || failed != nil || here != there {
		return fmt.Sprintf("%s is on another disk than %s. Outpost only moves projects on the same disk.", f.Path, show(above))
	}
	return ""
}

// git finds the worktrees that have to be repaired after the move, and settings of Git that would lead nowhere.
func (r *Record) git(ctx context.Context, say func(string, ...any)) error {
	var places []repositories.Place
	for _, folder := range []string{r.From, r.To} {
		if folder == r.To && holds(r.From, r.To) {
			continue
		}
		found, err := repositories.Find(ctx, folder)
		if err != nil {
			return err
		}
		places = append(places, found.Places...)
		for _, b := range found.Bare {
			places = append(places, repositories.Place{Git: b, Common: b})
		}
	}
	r.Repairs = nil
	for _, p := range places {
		at := p.Path
		if at == "" {
			at = p.Git
		}
		for _, l := range p.Leads() {
			if to, broken := r.breaks(l); broken {
				say("The Git settings of %s lead to %s, and would lead nowhere after that.", show(at), show(to))
			}
		}
		if p.Worktree || p.Broken != nil || r.folder(p.Common) == "" {
			continue
		}
		if slices.ContainsFunc(r.Repairs, func(one Repair) bool { return one.Path == p.Common }) { // found as a bare one as well
			continue
		}
		trees, err := repositories.Trees(p.Common)
		if err != nil {
			return err
		}
		repair := Repair{Path: p.Common}
		for _, t := range trees {
			switch {
			case t.There:
				if info, err := os.Stat(filepath.Join(t.Path, ".git")); err != nil || info.Mode().Perm()&0o200 == 0 {
					say("Git couldn’t find the worktree %s again, because its .git can’t be changed.", show(t.Path))
				}
				repair.Trees = append(repair.Trees, t.Path)
			case t.Locked:
				say("%s has the locked worktree %s, which isn’t there now. Connect its disk, or unlock it.", show(at), show(t.Path))
			default:
				// Git would write a .git into any folder that is only named here, and an agent can have written that name
				if _, err := os.Lstat(t.Path); err == nil {
					say("%s names %s as its worktree, but that doesn’t lead back to it. Run “git worktree repair” there first, or delete that folder.", show(at), show(t.Path))
				}
			}
		}
		if len(repair.Trees) > 0 {
			r.Repairs = append(r.Repairs, repair)
		}
	}
	if len(r.Repairs) > 0 {
		return usable(ctx)
	}
	return nil
}

// breaks says whether a path that is written down somewhere leads to something now, and to something else or nothing after the move.
func (r *Record) breaks(l repositories.Lead) (to string, broken bool) {
	to = l.To
	if filepath.IsAbs(to) {
		real, err := filepath.EvalSymlinks(to)
		return to, err == nil && (r.folder(to) != "" || r.folder(real) != "")
	}
	to = filepath.Join(l.From, l.To)
	if after := filepath.Join(r.where(l.From), l.To); after == r.where(to) {
		return to, false
	}
	_, err := os.Stat(to)
	return to, err == nil
}

// links finds the links that would break: in what moves, and beside it.
func (r *Record) links(ctx context.Context) (found []repositories.Lead, err error) {
	var mu sync.Mutex
	var working sync.WaitGroup
	free := make(chan struct{}, 2*runtime.NumCPU())
	var walk func(dir string)
	walk = func(dir string) {
		if ctx.Err() != nil {
			return
		}
		entries, _ := os.ReadDir(dir) // what can't be read, such as the data of a container, isn't known
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			switch {
			case e.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
				to, err := os.Readlink(path)
				if err != nil { // Windows has files that are neither, and some that are links
					continue
				}
				if at, broken := r.breaks(repositories.Lead{From: dir, To: to}); broken {
					mu.Lock()
					found = append(found, repositories.Lead{From: path, To: at})
					mu.Unlock()
				}
			case e.IsDir() && !(e.Name() == "objects" && filepath.Base(dir) == ".git"):
				select {
				case free <- struct{}{}:
					working.Go(func() { walk(path); <-free })
				default:
					walk(path)
				}
			}
		}
	}
	walk(r.From)
	if !holds(r.From, r.To) {
		walk(r.To)
	}
	working.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	slices.SortFunc(found, func(a, b repositories.Lead) int { return strings.Compare(a.From, b.From) })
	return found, nil
}
