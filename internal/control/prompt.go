package control

import (
	"context"
	"errors"
	"fmt"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The starting prompt has two parts: what Outpost tells each agent, and what the person wrote for all of them. This is for reading the first and changing the
// second. Nothing that comes from CloudReady gets here.

// Told is what Outpost tells an agent of the runner that starts now for a product, with these settings. Without a product, it is for the folder of all. It is
// also for a command, so it needs no Outpost that runs: of config, it takes Store, Runner, Repositories and NoSandbox.
func Told(ctx context.Context, config Config, s settings.Settings, product string) (string, error) {
	about := protocol.Product{ID: product}
	folder, only := s.CommonFolder, false
	if product != "" {
		p := s.Product(product)
		if p == nil {
			return "", errors.New("this computer isn’t connected to that product")
		}
		about.Name = p.Name
		folder, only = s.FolderOf(product)
	}
	if folder == "" {
		return "", errors.New("no folder is chosen yet, so no agent can start")
	}
	if err := there(folder); err != nil {
		return "", fmt.Errorf("%s isn’t there any more, so no agent can start", settings.Show(folder))
	}
	projects, _ := recallProjects(config.Store.Projects())
	silent := func(string, ...any) {}
	return config.Runner.Told(ctx, config.withLogins(agents.Job{Product: about, Folder: folder, Only: only, Settings: s, Sandbox: config.sandbox(s),
		Project: startsIn(ctx, config, projects.workedIn(product), folder, about, silent)}, "", silent))
}

// Told is that with the settings of now.
func (c *Control) Told(ctx context.Context, product string) (string, error) {
	return Told(ctx, c.config, c.now(), product)
}

// SetPrompt changes what the person tells every agent here. An error says why nothing was saved. The text is in no log.
func (c *Control) SetPrompt(text, where string) error {
	return c.Change("the starting prompt, "+where, func(s *settings.Settings) error { return s.SetPrompt(text) })
}

// sandbox is SandboxNone on a system that has none.
func (config Config) sandbox(s settings.Settings) protocol.Sandbox {
	if config.NoSandbox {
		return protocol.SandboxNone
	}
	return s.Sandbox
}

// withLogins gives a job with the logins that are open for it. `who` is for the log.
func (config Config) withLogins(job agents.Job, who string, log func(string, ...any)) agents.Job {
	if job.Settings.NeedsLogins() {
		job.Logins = config.Store.OpenLogins(job.Settings, func(path string, why error) {
			log("The login %s stays closed for %s: %v", settings.Show(path), who, why)
		})
	}
	return job
}
