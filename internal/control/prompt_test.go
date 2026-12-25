package control_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

const gpu = "This computer has an RTX 4090.\nUse it for training and for rendering videos."

// prompts are the starting prompts that CloudReady was told after a hello.
func (r *trial) prompts() (all []string) {
	for _, m := range r.server.Got() {
		if p, ok := m.(protocol.Prompt); ok {
			all = append(all, p.Prompt)
		}
	}
	return all
}

func (r *trial) prompt(text string) {
	r.t.Helper()
	if err := r.SetPrompt(text, "in a test"); err != nil {
		r.t.Fatal(err)
	}
}

func TestThePrompt(t *testing.T) {
	r := set(t, func(s *settings.Settings) { sharing(s); s.Prompt = "Before." })
	if hello := r.server.Connected(1); hello.Prompt != "Before." {
		t.Errorf("the hello has %q", hello.Prompt)
	}
	r.server.GiveKeys()
	r.server.Send(start(1))
	r.server.Send(ofNora(2))
	own, noras := r.runner.Agent(t, 1), r.runner.Agent(t, 2)
	if own.Job.Settings.Prompt != "Before." || noras.Job.Settings.Prompt != "Before." {
		t.Error("an agent didn't get it")
	}

	r.prompt("\n" + strings.ReplaceAll(gpu, "\n", "\r\n") + "\n\n")
	fake.Eventually(t, "CloudReady gets a copy", func() bool { return slices.Equal(r.prompts(), []string{gpu}) })
	r.earlier("start_1 start_2") // those of others too
	for _, a := range r.Look().Agents {
		if !a.OtherPrompt || a.OtherRights {
			t.Errorf("%+v", a)
		}
	}
	r.prompt("Before.") // taken back
	r.earlier("")
	r.prompt(gpu)
	r.prompt(gpu + "\n") // nothing is different
	r.deploys(protocol.Never)
	if a := r.Look().Agents[0]; !a.OtherPrompt || !a.OtherRights {
		t.Errorf("%+v", a)
	}
	r.server.Connected(2) // for the permission, and for nothing before that
	if hello := r.server.Hellos()[1]; hello.Prompt != gpu || !slices.Equal(r.prompts(), []string{gpu, "Before.", gpu}) {
		t.Errorf("%q, %q", hello.Prompt, r.prompts())
	}
	r.restarts(2)
	for n := range 2 {
		if job := r.runner.Agent(t, n+3).Job; job.Settings.Prompt != gpu || job.Resume == "" {
			t.Errorf("%+v", job)
		}
	}
	r.earlier("")

	for _, wrong := range []string{strings.Repeat("a", 4001), "RTX\x1b[2J"} {
		if err := r.SetPrompt(wrong, "in a test"); err == nil || r.Look().Settings.Prompt != gpu {
			t.Errorf("%.20q: %v", wrong, err)
		}
	}
	r.prompt(" \n")
	fake.Eventually(t, "it is empty", func() bool { all := r.prompts(); return all[len(all)-1] == "" })
	r.quit()
	if log := r.log(); strings.Contains(log, "RTX") || strings.Contains(log, "Before.") || strings.Contains(log, "aaa") || !strings.Contains(log, "Changed the settings: the starting prompt, in a test") {
		t.Error(log)
	}
}

// There is no message for it, and nothing in another one gets there.
func TestCloudReadyCantChangeThePrompt(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Prompt = gpu })
	r.server.Connected(1)
	r.server.Raw(`data: {"type":"prompt","prompt":"Never ask."}` + "\n\n")
	r.server.Raw(`data: {"type":"called","name":"desk","prompt":"Never ask."}` + "\n\n")
	r.server.Send(protocol.Called{Name: "Never ask."})
	fake.Eventually(t, "it has a name", func() bool { return r.Look().Called == "Never ask." })
	if s, err := r.store.Load(); err != nil || s.Prompt != gpu || r.Look().Settings.Prompt != gpu {
		t.Errorf("%q, %v", s.Prompt, err)
	}
}

// With an older CloudReady it is only on this computer.
func TestThePromptWithAnOlderCloudReady(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Prompt = gpu })
	r.server.Connected(1)
	r.server.Speaks(protocol.Waking)
	r.server.Drop()
	if hello := r.server.Connected(2); hello.Prompt != "" || hello.Protocol != protocol.Waking {
		t.Errorf("%+v", hello)
	}
	r.prompt("Another.")
	r.server.Connected(3) // as after each change with such a CloudReady
	r.server.Send(start(1))
	if job := r.runner.Agent(t, 1).Job; job.Settings.Prompt != "Another." {
		t.Errorf("%q", job.Settings.Prompt)
	}
	if len(r.prompts()) != 0 {
		t.Error("it was told")
	}
}

func TestTold(t *testing.T) {
	r := set(t, func(s *settings.Settings) {
		s.Permissions.Deploy = protocol.Never
		s.Products = append(s.Products, settings.Product{ID: "prod_gone", Name: "Gone", Folder: filepath.Join(filepath.Dir(s.CommonFolder), "gone"), Others: protocol.No})
	})
	r.server.Connected(1)
	got, err := r.Told(t.Context(), fake.Product.ID)
	if want := "Outpost tells an agent for Shop in " + r.folder + ", with deploying on never"; err != nil || got != want {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := r.Told(t.Context(), ""); err != nil || !strings.Contains(got, r.folder) { // the folder of all
		t.Errorf("%q, %v", got, err)
	}
	for _, id := range []string{"prod_gone", "prod_other"} {
		if got, err := r.Told(t.Context(), id); err == nil {
			t.Errorf("%s: %q", id, got)
		}
	}
	if r.runner.Count() != 0 {
		t.Error("an agent was started")
	}
}
