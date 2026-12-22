package link

import (
	"context"
	"sync"

	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

// Outbox has the messages that still have to go to CloudReady, in the order in which things happened.
type Outbox struct {
	mu      sync.Mutex
	waiting []protocol.FromComputer
	changed chan struct{}
}

func NewOutbox() *Outbox { return &Outbox{changed: make(chan struct{})} }

// Put adds a message.
func (o *Outbox) Put(m protocol.FromComputer) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.waiting = append(o.waiting, m)
	o.tell()
}

// Restart drops all of them, and begins with others. It belongs to a new Hello, which says everything that counts.
func (o *Outbox) Restart(with ...protocol.FromComputer) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.waiting = with
	o.tell()
}

// Empty waits until all of them arrived or were refused, or until ctx ends.
func (o *Outbox) Empty(ctx context.Context) {
	for {
		o.mu.Lock()
		empty, changed := len(o.waiting) == 0, o.changed
		o.mu.Unlock()
		if empty {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// first gives the oldest, if there is one, and a channel that closes when something changes.
func (o *Outbox) first() (protocol.FromComputer, <-chan struct{}) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.waiting) == 0 {
		return nil, o.changed
	}
	return o.waiting[0], o.changed
}

func (o *Outbox) done() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.waiting = o.waiting[1:]
	o.tell()
}

func (o *Outbox) tell() {
	close(o.changed)
	o.changed = make(chan struct{})
}
