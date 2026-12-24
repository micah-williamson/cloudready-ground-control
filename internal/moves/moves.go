// Package moves moves projects into the folder of their product, and back. Only the person at this computer can have that done.
//
//	plan.go         finds the projects in a folder, and whose each seems to be. It changes nothing
//	check.go        looks for all that is in the way, before anything moves
//	move.go         moves them, writes down what it does, and takes back what wasn't finished
//	git.go          starts git, for the worktrees
//	moves_….go      what is different on each system
//
// Moving is renaming. Nothing is ever copied, deleted or replaced, so a project is always whole, in one of the two places.
package moves

import (
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Record is one move, as it is written down before it begins.
type Record struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Product string    `json:"product"` // its id
	Name    string    `json:"name"`    // and its name
	From    string    `json:"from"`
	To      string    `json:"to"`
	// Projects are the names of those that move, for people.
	Projects []string `json:"projects"`
	// Folders are all folders that move, below From, and later below To. None is in another.
	Folders []Folder `json:"folders"`
	// Made are folders that aren't there before, the outermost first.
	Made []string `json:"made"`
	// Repairs are the repositories with worktrees. Git has the full paths of those written down on both sides.
	Repairs []Repair `json:"repairs"`
	// Undoes is the id of the move that this one takes back, or empty.
	Undoes string `json:"undoes"`
	// Before is the folder that the product had, or empty when it was in the one of all.
	Before string `json:"before"`

	State State `json:"state"`
	// Began is how many of Folders were begun. The others weren't touched.
	Began int `json:"began"`
}

// Folder is one that moves.
type Folder struct {
	Path string `json:"path"` // below From
	// Is tells the folder apart from another one that has its place later.
	Is string `json:"is"`
}

// Repair is a repository whose worktrees have to find it again. All paths are full ones, from before the move.
type Repair struct {
	Path  string   `json:"path"`  // where git is started
	Trees []string `json:"trees"` // also those that stay where they are
}

type State string

const (
	Moving State = "moving"
	Back   State = "back"  // it goes back
	Moved  State = "moved" // all of it is in the new place. The settings may not say so yet
	Done   State = "done"
)

// where gives the place of a path after the move.
func (r *Record) where(path string) string {
	for _, f := range r.Folders {
		if rel, ok := inside(filepath.Join(r.From, f.Path), path); ok {
			return filepath.Join(r.To, f.Path, rel)
		}
	}
	return path
}

// Where is the place of a path after the move. One that didn't move is the same.
func (r Record) Where(path string) string { return r.where(path) }

// InTheWay is why nothing was moved. Each reason is a sentence.
type InTheWay struct{ Reasons []string }

func (e *InTheWay) Error() string { return "nothing was moved. " + strings.Join(e.Reasons, " ") }

// Reasons gives what is in the way, or nothing when an error is something else.
func Reasons(err error) []string {
	if e, ok := errors.AsType[*InTheWay](err); ok {
		return e.Reasons
	}
	return nil
}

// inside gives a path as seen from a folder that it is in, or that it is. On systems where upper and lower case are the same in names, they are here too.
func inside(folder, path string) (rel string, ok bool) {
	if runtime.GOOS != "linux" && len(path) >= len(folder) && strings.EqualFold(path[:len(folder)], folder) {
		folder = path[:len(folder)]
	}
	rel, err := filepath.Rel(folder, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

func holds(folder, path string) bool {
	_, ok := inside(folder, path)
	return ok
}

func show(path string) string { return settings.Show(path) }

// some names a few of many.
func some(names []string) string {
	names = slices.Compact(slices.Clone(names))
	const most = 4
	switch n := len(names); {
	case n == 1:
		return names[0]
	case n > most:
		return strings.Join(names[:most-1], ", ") + " and " + number(n-most+1, "other")
	default:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
}
