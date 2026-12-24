package control

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
)

// Terminals finds the agents in terminals, and ends one. It is a terminals.Finder.
type Terminals interface {
	Look(context.Context) ([]terminals.Terminal, error)
	// Blocked says which of those that Look found last wait for something that can only be answered there.
	Blocked(context.Context) ([]protocol.BlockedTerminal, error)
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
	c.finder, c.found, c.blocked = nil, nil, []protocol.BlockedTerminal{}
	if c.config.Terminals != nil {
		c.finder = c.config.Terminals(server)
	}
	finder := c.finder
	c.mu.Unlock()
	if finder == nil {
		close(over)
		return over
	}
	trouble, unread := "", ""
	look := func() {
		limited, done := context.WithTimeout(ctx, longestSearch)
		defer done()
		found, err := finder.Look(limited)
		if ctx.Err() != nil {
			return
		}
		blocked, no := []protocol.BlockedTerminal{}, error(nil)
		if len(found) > 0 && c.tellsBlocked() { // it starts Claude Code for a moment, so not without a reason
			if blocked, no = finder.Blocked(limited); ctx.Err() != nil {
				return
			}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if no != nil {
			if no.Error() != unread {
				c.log("What agents in terminals wait for can't be read: %v", no)
			}
			unread, blocked = no.Error(), []protocol.BlockedTerminal{}
		} else {
			unread = ""
		}
		if blocked = blocked[:min(len(blocked), protocol.MaxTerminals)]; !slices.Equal(blocked, c.blocked) {
			c.blocked = blocked
			if c.knowsNeeds() {
				c.out.Put(protocol.Blocked{Terminals: blocked})
			}
		}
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
			maps.DeleteFunc(c.migrating, func(hash string, _ bool) bool { return !slices.Contains(named, hash) })
			c.tell()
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

// tellsBlocked says whether CloudReady wants to know which ones are blocked. Before the first connection nobody knows, so then it does.
func (c *Control) tellsBlocked() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.speaks == 0 || c.knowsNeeds()
}

// movable are the agents in terminals that CloudReady is offered, and that an agent can take over from: all that were found, wherever they work. Where
// the new one works then is up to takesOverIn. While no folder is chosen, there are none.
func (c *Control) movable() []terminals.Terminal {
	if len(c.settings.Folders()) == 0 {
		return nil
	}
	return c.found[:min(len(c.found), protocol.MaxTerminals)]
}

// takesOverIn says where an agent works that takes over from one in `theirs`: there when that is in the folder of the agents, and else in that folder
// itself, so that it gets nothing outside of it. It is a path without links.
func takesOverIn(folder, theirs string) string {
	for _, path := range []string{theirs, folder} {
		if found, err := within(folder, path); err == nil {
			return found
		}
	}
	return folder // it isn't there any more, so nothing starts
}

// Terminal is an agent in a terminal, as the person sees it. Which chat it is in, only CloudReady knows.
type Terminal struct {
	Hash   string `json:"hash"`
	Folder string `json:"folder"`
	// Asked says that the person pressed "Migrate" for it here. It moves once it has finished its task, unless that was taken back in CloudReady.
	Asked bool `json:"asked"`
}

// terminals are those that the person can migrate now. One that an agent takes over from already isn't one of them.
func (c *Control) terminals() []Terminal {
	list := []Terminal{}
	if c.status.State != link.Connected || c.speaks < protocol.Sharing {
		return list
	}
	for _, t := range c.movable() {
		if !slices.ContainsFunc(c.live, func(a *agent) bool { return a.takes != nil && a.takes.Hash == t.Hash }) {
			list = append(list, Terminal{Hash: t.Hash, Folder: settings.Show(t.Folder), Asked: c.migrating[t.Hash]})
		}
	}
	return list
}

// Migrate has CloudReady move the chat of an agent in a terminal to Outpost, as "Migrate" in the chat does. It says whether that agent is still there.
func (c *Control) Migrate(hash string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.terminals(), func(t Terminal) bool { return t.Hash == hash })
	if i < 0 || c.ending {
		return false
	}
	c.log("Asked CloudReady to migrate the agent in a terminal in %s", c.terminals()[i].Folder)
	if c.migrating == nil {
		c.migrating = map[string]bool{}
	}
	c.migrating[hash] = true
	c.out.Put(protocol.Migrate{Terminal: hash})
	c.tell()
	return true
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
		limited, done := context.WithTimeout(context.Background(), longestEnd) // also when Outpost ends now: it was asked to end already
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
