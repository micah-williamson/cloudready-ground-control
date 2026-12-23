package control

import (
	"context"
	"slices"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/link"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
	"github.com/oknormal/cloudready-ground-control/internal/terminals"
)

// Terminals finds the agents in terminals, and ends one. It is a terminals.Finder.
type Terminals interface {
	Look(context.Context) ([]terminals.Terminal, error)
	End(context.Context, terminals.Terminal) (protocol.How, error)
}

const (
	// longestSearch is how long one look can take.
	longestSearch = 10 * time.Second
	// longestEnd is more than the program has for its end, with a look before that.
	longestEnd = 30 * time.Second
)

// search looks for agents in terminals until ctx ends: once before the first hello, each time that the connection is back, and every now and then while
// it is there. The channel closes when it doesn't look any more.
func (c *Control) search(ctx context.Context, server string) <-chan struct{} {
	over := make(chan struct{})
	c.mu.Lock()
	c.finder, c.found = nil, nil
	if c.config.Terminals != nil {
		c.finder = c.config.Terminals(server)
	}
	finder := c.finder
	c.mu.Unlock()
	if finder == nil {
		close(over)
		return over
	}
	trouble := ""
	look := func() {
		limited, done := context.WithTimeout(ctx, longestSearch)
		defer done()
		found, err := finder.Look(limited)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		now := ""
		if err != nil {
			now = err.Error()
		}
		if now != "" && now != trouble {
			c.log("Agents in terminals can't be found: %v", err)
		}
		trouble = now
		c.found = found
		if named := hashes(c.movable()); !slices.Equal(named, c.named) {
			c.named = named
			c.out.Put(protocol.Terminals{Terminals: named})
		}
	}
	look()
	go func() {
		defer close(over)
		for {
			c.mu.Lock()
			back := c.back
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-back:
				look()
			case <-time.After(c.config.Times.Search):
				if c.Look().Link.State == link.Connected {
					look()
				}
			}
		}
	}()
	return over
}

// movable are those that work in the folder of the agents now, with their folder as a path without links. No other one is ever named to CloudReady.
func (c *Control) movable() []terminals.Terminal {
	var all []terminals.Terminal
	for _, t := range c.found {
		if c.settings.Folder == "" || len(all) == protocol.MaxTerminals {
			break
		}
		if folder, err := within(c.settings.Folder, t.Folder); err == nil {
			t.Folder = folder
			all = append(all, t)
		}
	}
	return all
}

func hashes(all []terminals.Terminal) []string {
	list := []string{}
	for _, t := range all {
		list = append(list, t.Hash)
	}
	return list
}

// endTerminal is an End: the agent of this start took over, so the one in the terminal can go. Only the one that the start named can be meant, and only
// while the new one runs. The rest is checked by terminals.Finder.End.
func (c *Control) endTerminal(start string) {
	if known := c.starts.find(start); known != nil && known.Ended != "" { // the answer got lost
		c.out.Put(protocol.Ended{Start: start, How: known.Ended})
		return
	}
	a := c.find(start)
	if a == nil || a.takes == nil || a.state != protocol.Running || c.finder == nil {
		c.log("CloudReady asked to end an agent in a terminal, but nothing that runs here took over from one")
		c.out.Put(protocol.Ended{Start: start, How: protocol.NotClosed})
		return
	}
	if a.closing {
		return // it says so when that is over
	}
	a.closing = true
	finder, old := c.finder, *a.takes
	c.log("Ending the agent in a terminal in %s: %s took over", settings.Show(old.Folder), a.about())
	c.working.Go(func() {
		limited, done := context.WithTimeout(context.Background(), longestEnd) // also when Ground Control ends now: it was asked to end already
		defer done()
		how, err := finder.End(limited, old)
		c.mu.Lock()
		defer c.mu.Unlock()
		a.closing = false
		switch how {
		case protocol.Closed:
			c.log("The agent in the terminal ended")
		case protocol.Gone:
			c.log("The agent in the terminal had ended before")
		default:
			c.log("The agent in the terminal is still there: %v", err)
		}
		if how != protocol.NotClosed { // that one can be tried again
			c.saved(c.starts.ended(start, how))
		}
		c.out.Put(protocol.Ended{Start: start, How: how})
	})
}
