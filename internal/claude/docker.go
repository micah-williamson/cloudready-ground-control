package claude

import (
	"sync"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// dockers is what the agents share of their Dockers: the programs, and the images of each product.
type dockers struct {
	mu    sync.Mutex
	users int
	store docker.Store
	fetch *docker.Fetcher
}

// use is called for as long as an agent runs. Before the first one, what nobody uses any more is deleted.
func (d *dockers) use(store settings.Store) (end func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.store = docker.Store{Folder: store.Docker()}
	if d.fetch == nil {
		d.fetch = &docker.Fetcher{Folder: d.store.Programs()}
	}
	if d.users == 0 && !d.fetch.Busy() {
		d.store.Clean()
	}
	d.users++
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.users--
	}
}

// of gives the Docker of an agent, or nil on a system where there is none.
func (d *dockers) of(job agents.Job) (*sandbox.Docker, error) {
	if !docker.Supported() {
		return nil, nil
	}
	images, err := d.store.Of(job.Product.ID)
	if err != nil {
		return nil, err
	}
	push := docker.Never
	switch job.Settings.Permissions.Deploy {
	case protocol.Allow:
		push = docker.Always
	case protocol.Ask:
		push = docker.AskedFirst
	}
	return &sandbox.Docker{Programs: d.store.Programs(), Images: images, Fetch: d.fetch, Push: push}, nil
}
