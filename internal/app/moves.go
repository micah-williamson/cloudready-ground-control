package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Projects only move when the person says so here, in a terminal that they type in, or in the window of Outpost. An agent has neither, and no flag of a
// command moves anything.

// movesThere gives the moves that can be undone, or finished, and how each is offered. One without an id is the one to finish.
func (a App) movesThere() (there []control.Moved, lines []string, err error) {
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if errors.Is(err, local.ErrNotRunning) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if why := said.State.HalfMoved; why != "" {
		there = append(there, control.Moved{})
		lines = append(lines, "Try again: projects were only partly moved. "+why)
	}
	for _, m := range said.State.Moves {
		there = append(there, m)
		lines = append(lines, fmt.Sprintf("Undo: move %s of %s back to %s", strings.Join(m.Projects, ", "), m.Name, m.From))
	}
	return there, lines, nil
}

// moveBack undoes a move, or finishes the one that was only done in part.
func (a App) moveBack(ctx context.Context, m control.Moved) error {
	do, done := local.UndoMove, fmt.Sprintf("Moved back to %s: %s", m.From, strings.Join(m.Projects, ", "))
	if m.ID == "" {
		do, done = local.FinishMove, "All projects are in one place again."
	} else if answer, err := a.Terminal.Ask(ctx, ask.Question{Title: fmt.Sprintf("Move the projects of %s back?", m.Name),
		Text: fmt.Sprintf("From %s to %s: %s. What came into the folder since then stays there.", m.To, m.From, strings.Join(m.Projects, ", ")), Yes: "Move back", No: "Cancel"}); err != nil || answer != ask.Yes {
		return err
	}
	moved, err := a.moves(ctx, do, m.ID, nil)
	if err == nil && moved {
		fmt.Fprintln(a.Out, "\n"+done)
	}
	return err
}

// moves does it until it worked, or until the person has enough. It says whether it worked.
func (a App) moves(ctx context.Context, do, id string, projects []string) (bool, error) {
	for {
		fmt.Fprintln(a.Out, "Looking for what is in the way…")
		said, err := local.AskToMove(a.Store.Socket(), do, id, "", projects)
		if err != nil {
			return false, err
		}
		if said.Failed == "" {
			return true, nil
		}
		if len(said.Reasons) == 0 {
			return false, errors.New(said.Failed)
		}
		answer, err := a.Terminal.Ask(ctx, ask.Question{Title: "Nothing was moved", Text: strings.Join(said.Reasons, "\n"), Yes: "Try again", No: "Close"})
		if err != nil || answer != ask.Yes {
			return false, err
		}
	}
}

// comesAlong asks which projects move into the new folder of a product, and has them moved. It says whether the product has the folder then, and whether the
// person changed their mind, so that nothing should change.
func (a App) comesAlong(ctx context.Context, p settings.Product, place control.Place) (given, closed bool, err error) {
	said, err := local.AskToMove(a.Store.Socket(), local.PlanMove, p.ID, place.Path, nil)
	if errors.Is(err, local.ErrNotRunning) {
		fmt.Fprintln(a.Out, "Outpost isn't running, so no projects can move along.")
		return false, false, nil
	}
	if err == nil && said.Failed != "" {
		err = errors.New(said.Failed)
	}
	m := said.Moving
	if err != nil || !m.Asks() {
		return false, false, err
	}
	if m.Cant != "" {
		answer, err := a.Terminal.Ask(ctx, ask.Question{Title: "No projects can move along", Text: m.Cant, Yes: "Start empty", No: "Cancel"})
		return false, answer != ask.Yes, err
	}
	var chosen []string
	for _, one := range m.Projects {
		if one.Chosen {
			chosen = append(chosen, one.ID)
		}
	}
	for {
		text := fmt.Sprintf("%s\nFrom %s to %s. Nothing moves before you type \"move\".\n", m.Title(), m.From, m.To)
		for i, one := range m.Projects {
			mark := " "
			if slices.Contains(chosen, one.ID) {
				mark = "x"
			}
			line := fmt.Sprintf("  %d  [%s] %s", i+1, mark, protocol.Line(one.ID, 200))
			if about := one.About(); about != "" {
				line += ": " + about
			}
			text += line + "\n"
			if len(one.Folders) > 1 {
				var all []string
				for _, path := range one.Folders {
					all = append(all, settings.Show(path))
				}
				text += "         " + strings.Join(all, ", ") + "\n"
			}
		}
		if stay := m.Stays(); stay != "" {
			text += stay + "\n"
		}
		text += control.MoveNote
		does := ""
		if err := a.Terminal.Line(ctx, text, "Type \"move\", a number to choose a project or leave it out, \"empty\" to start with an empty folder, or \"later\": ", func(said string) bool {
			said = strings.ToLower(said)
			n, err := strconv.Atoi(said)
			if err == nil && n >= 1 && n <= len(m.Projects) || said == "move" && len(chosen) > 0 || said == "empty" || said == "later" {
				does = said
			}
			return does != ""
		}); err != nil {
			return false, true, err
		}
		switch does {
		case "", "later":
			return false, true, nil
		case "empty":
			return false, false, nil
		case "move":
			moved, err := a.moves(ctx, local.Move, m.ID, chosen)
			if err == nil && moved {
				fmt.Fprintf(a.Out, "\nMoved to %s: %s. Agents of %s work there from now on.\n", m.To, strings.Join(chosen, ", "), m.Name)
			}
			return moved, !moved, err
		}
		n, _ := strconv.Atoi(does)
		id := m.Projects[n-1].ID
		if i := slices.Index(chosen, id); i >= 0 {
			chosen = slices.Delete(chosen, i, i+1)
		} else {
			chosen = append(chosen, id)
		}
	}
}
