package control

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/private"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
)

const (
	// remembered is how long the id of a start is known, so that one that comes twice starts one agent.
	remembered = 24 * time.Hour
	// mostStarts is more than anyone starts in that time. It keeps the file small, whatever CloudReady sends.
	mostStarts = 2000
)

// start is what is remembered about one, also after a restart. There is no key and no name in it.
type start struct {
	protocol.AgentState
	At time.Time `json:"at"`
	// Told says that CloudReady heard how it ended.
	Told bool `json:"told"`
	// Ended is what became of the agent in a terminal that this one took over from, once that is over.
	Ended protocol.How `json:"ended,omitzero"`
}

// memory has the starts, the oldest first.
type memory struct {
	path string
	all  []start
}

// recall reads the file. Agents that were there when Ground Control crashed are gone, so they are stopped.
func recall(path string) (*memory, error) {
	m := &memory{path: path}
	data, err := private.Read(path, 1<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &m.all)
	}
	if err != nil {
		m.all = nil
		os.Remove(path)
		return m, err
	}
	for i := range m.all {
		if !m.all[i].State.Ends() {
			m.all[i].AgentState = protocol.AgentState{Start: m.all[i].Start, State: protocol.Stopped}
		}
	}
	return m, nil
}

func (m *memory) find(id string) *start {
	i := slices.IndexFunc(m.all, func(s start) bool { return s.Start == id })
	if i < 0 {
		return nil
	}
	return &m.all[i]
}

// set remembers how the agent of a start is doing.
func (m *memory) set(state protocol.AgentState) error {
	if known := m.find(state.Start); known != nil {
		known.AgentState = state
		return m.save()
	}
	m.all = slices.DeleteFunc(m.all, func(s start) bool { return s.State.Ends() && time.Since(s.At) > remembered })
	if len(m.all) >= mostStarts {
		return errors.New("there were too many starts in the last 24 hours")
	}
	m.all = append(m.all, start{AgentState: state, At: time.Now()})
	err := m.save()
	if err != nil {
		m.all = m.all[:len(m.all)-1]
	}
	return err
}

// ended remembers what became of the agent that this one took over from.
func (m *memory) ended(id string, how protocol.How) error {
	known := m.find(id)
	if known == nil {
		return nil
	}
	known.Ended = how
	return m.save()
}

// told remembers that CloudReady heard about these.
func (m *memory) told(states ...protocol.AgentState) error {
	changed := false
	for _, state := range states {
		if known := m.find(state.Start); known != nil && known.AgentState == state && state.State.Ends() && !known.Told {
			known.Told, changed = true, true
		}
	}
	if !changed {
		return nil
	}
	return m.save()
}

// untold are those that ended without CloudReady having heard it.
func (m *memory) untold() []protocol.AgentState {
	var found []protocol.AgentState
	for _, s := range m.all {
		if s.State.Ends() && !s.Told {
			found = append(found, s.AgentState)
		}
	}
	return found
}

func (m *memory) save() error {
	data, err := json.Marshal(m.all)
	if err != nil {
		return err
	}
	return private.Write(m.path, data)
}
