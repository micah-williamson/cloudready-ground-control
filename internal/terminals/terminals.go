// Package terminals finds the agents that run in terminals on this computer, without Ground Control, and ends one of them when another agent took over
// from it.
//
//	terminals.go    finds them, and ends one
//	claude.go       says what is Claude Code, and which key it connected with
//	linux.go …      reads and ends processes, for each system
//
// The programs here belong to the person and not to Ground Control, so everything is checked before one is ended: see Finder.End.
//
// Command lines can have keys and other secrets in them. They are only read from Claude Code and from Node.js, which runs older versions of it. Only the
// hash of the key leaves this package, and nothing else of them is stored, or in an error.
package terminals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/protocol"
)

// patience is how long a program has for its end.
const patience = 10 * time.Second

// Terminal is an agent in a terminal. It is only made by Look, and stands for that one process: End takes no other.
type Terminal struct {
	// Hash is the SHA-256 of the key that it connected with, in hex. CloudReady knows the connection by it.
	Hash string
	// Folder is where it works, as a full path.
	Folder  string
	process identity
}

// identity is one process. Its number alone isn't enough, because the system gives it to another one later.
type identity struct {
	pid     int
	started uint64 // when, in what the system counts in
}

type process struct {
	identity
	parent int
}

// errGone says that a process has ended, also when another one has its number now.
var errGone = errors.New("it has ended")

// Finder finds those that are connected to one CloudReady.
type Finder struct {
	// Server is the address of that CloudReady, without a slash at the end. Without one, nothing is found.
	Server string
	// Program gives the installed Claude Code, as a full path without links.
	Program func() (string, error)
	// States gives what each session of Claude Code on this computer waits for, by the number of its process. Those that wait for nothing aren't in it.
	States func(ctx context.Context) (map[int]protocol.Waits, error)

	mu   sync.Mutex
	list map[string]identity // what the last Look found, by hash
	runs map[int]string      // the hash for each process with its key: those that it started can be the ones that Claude Code lists

	// For tests, which can't be another process or wait that long.
	self     int
	patience time.Duration
}

// Look gives all of them. What it gave before and doesn't give now can't be ended any more.
func (f *Finder) Look(ctx context.Context) ([]Terminal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list, f.runs = nil, nil
	found, err := f.look(ctx)
	if err != nil {
		return nil, err
	}
	f.list = map[string]identity{}
	for _, t := range found {
		f.list[t.Hash] = t.process
	}
	return found, nil
}

func (f *Finder) look(ctx context.Context) ([]Terminal, error) {
	if f.Server == "" {
		return nil, nil
	}
	installed, err := f.Program()
	if err != nil {
		return nil, err
	}
	all, err := processes()
	if err != nil {
		return nil, err
	}
	self := f.self
	if self == 0 {
		self = os.Getpid()
	}
	tree := family(all)
	f.runs = map[int]string{}
	same := map[string][]Terminal{} // by hash
	for _, p := range all {
		// The agents of Ground Control are below it. What it runs in itself can't be ended either: Ground Control would end as well
		if p.pid == self || tree.above(p.pid, self) || tree.above(self, p.pid) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		t, err := f.read(ctx, p.identity, installed)
		if errors.Is(err, errCantHold) {
			return nil, err
		}
		if err == nil && t.Hash != "" { // one that can't be read isn't one of this person, or has ended
			same[t.Hash] = append(same[t.Hash], t)
		}
	}
	var found []Terminal
	for _, some := range same {
		// Two that have the same key can only be told apart when one started the other
		top := slices.DeleteFunc(slices.Clone(some), func(t Terminal) bool {
			return slices.ContainsFunc(some, func(other Terminal) bool { return tree.above(other.process.pid, t.process.pid) })
		})
		if len(top) == 1 && !slices.ContainsFunc(some, func(t Terminal) bool { return t != top[0] && !tree.above(top[0].process.pid, t.process.pid) }) {
			found = append(found, top[0])
			for _, t := range some {
				f.runs[t.process.pid] = t.Hash
			}
		}
	}
	slices.SortFunc(found, func(a, b Terminal) int { return strings.Compare(a.Hash, b.Hash) })
	return found, nil
}

// Blocked says which of those that the last Look found wait for something, by asking Claude Code itself. It only reads.
func (f *Finder) Blocked(ctx context.Context) ([]protocol.BlockedTerminal, error) {
	blocked := []protocol.BlockedTerminal{}
	if f.States == nil {
		return blocked, nil
	}
	f.mu.Lock()
	runs := f.runs // Look makes a new one each time
	f.mu.Unlock()
	states, err := f.States(ctx)
	if err != nil {
		return nil, err
	}
	for pid, waits := range states {
		hash, ok := runs[pid]
		if ok && !slices.ContainsFunc(blocked, func(b protocol.BlockedTerminal) bool { return b.Terminal == hash }) {
			blocked = append(blocked, protocol.BlockedTerminal{Terminal: hash, Waits: waits})
		}
	}
	slices.SortFunc(blocked, func(a, b protocol.BlockedTerminal) int { return strings.Compare(a.Terminal, b.Terminal) })
	return blocked, nil
}

// read gives the agent that a process is, or one without a hash when it is something else.
func (f *Finder) read(ctx context.Context, id identity, installed string) (Terminal, error) {
	o, err := open(id)
	if err != nil {
		return Terminal{}, err
	}
	defer o.close()
	hash, err := f.hash(o, installed)
	if err != nil || hash == "" {
		return Terminal{}, err
	}
	folder, err := o.folder(ctx)
	if err != nil {
		return Terminal{}, err
	}
	if !o.there() { // so all that was read is of this process, and not of one with the same number
		return Terminal{}, errGone
	}
	return Terminal{hash, folder, id}, nil
}

// hash is that of the key, or empty when the process isn't Claude Code or isn't connected to Server.
func (f *Finder) hash(o *opened, installed string) (string, error) {
	program, err := o.program()
	if err != nil {
		return "", err
	}
	script := isNode(program)
	if !script && !isClaude(program, installed) {
		return "", nil
	}
	arguments, err := o.arguments()
	if err != nil {
		return "", err
	}
	if script && !runsClaude(arguments, installed) {
		return "", nil
	}
	key := keyIn(arguments, f.Server)
	if key == "" {
		return "", nil
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:]), nil
}

// End asks an agent in a terminal to end, and waits until it did. It is never forced. All of this has to be true for that:
//
//   - Look found this very process, and finds it again now: with its number and the time that it started, as one of this user, and as the only one
//     with its key.
//   - Right before the signal it is still that process, it is Claude Code, and it has the key with this hash for this CloudReady on its command line.
//
// Closed and Gone come without an error. With NotClosed, the error says why. There is nothing of a command line in it.
func (f *Finder) End(ctx context.Context, t Terminal) (protocol.How, error) {
	if _, err := f.Look(ctx); err != nil {
		return protocol.NotClosed, err
	}
	f.mu.Lock()
	listed, ok := f.list[t.Hash]
	f.mu.Unlock()
	o, err := open(t.process)
	if errors.Is(err, errGone) {
		return protocol.Gone, nil
	}
	if err != nil {
		return protocol.NotClosed, err
	}
	defer o.close()
	if !ok || listed != t.process {
		return protocol.NotClosed, errors.New("it isn't certain any more which program it is")
	}
	installed, err := f.Program()
	if err != nil {
		return protocol.NotClosed, err
	}
	hash, err := f.hash(o, installed)
	if err == nil && hash != t.Hash {
		err = errors.New("it isn't the agent any more that it was")
	}
	if err == nil {
		err = o.end()
	}
	switch {
	case errors.Is(err, errGone) || err != nil && !o.there():
		return protocol.Gone, nil
	case err != nil:
		return protocol.NotClosed, err
	}
	wait := f.patience
	if wait == 0 {
		wait = patience
	}
	if !o.ended(ctx, wait) {
		return protocol.NotClosed, fmt.Errorf("it was asked to end, and is still there after %v", wait)
	}
	return protocol.Closed, nil
}

// parents says which process started which.
type parents map[int]int

func family(all []process) parents {
	started := map[int]uint64{}
	for _, p := range all {
		started[p.pid] = p.started
	}
	tree := parents{}
	for _, p := range all {
		// One that is younger than its child only has the number of the parent
		if at, ok := started[p.parent]; ok && at <= p.started {
			tree[p.pid] = p.parent
		}
	}
	return tree
}

// above says whether the first one started the second, also with others in between.
func (tree parents) above(first, second int) bool {
	for range len(tree) + 1 {
		parent, ok := tree[second]
		if !ok || parent == second {
			return false
		}
		if parent == first {
			return true
		}
		second = parent
	}
	return false
}
