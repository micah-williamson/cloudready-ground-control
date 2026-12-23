package claude

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/micah-williamson/cloudready-ground-control/internal/agents"
	"github.com/micah-williamson/cloudready-ground-control/internal/browser"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

// showPage is the tool with which an agent shows a page to the person. All it can say is a port.
const showPage = "show_page"

var pageTool = func() tool {
	t := tool{Name: showPage, Description: "Shows a page of your server to the person, in a window on their computer. " +
		"There is one window for you: with this again, it shows the page anew. Tell them in the chat what they see."}
	t.Input.Type, t.Input.Required = "object", []string{"port"}
	t.Input.Properties = map[string]property{"port": {Type: "integer", Description: "One of GROUND_CONTROL_PORTS, where your server listens."}}
	return t
}()

// page is the window of an agent. It is the same one after Claude Code was started again, so that it still counts that the person closed it.
type page struct {
	host   agents.Host
	window *browser.Browser

	mu   sync.Mutex
	seen map[string]bool // messages of the person
}

// newPage gives nil when the person doesn't want such a window, or when there can't be one.
func (r *Runner) newPage(job agents.Job, host agents.Host, work string) *page {
	s := job.Settings
	if r.Screen == nil || !browser.Supported || job.Sandbox != protocol.SandboxOn || s.BrowserLocalhost != settings.OwnPorts && s.BrowserLocalhost != settings.AllPorts {
		return nil
	}
	return &page{host: host, seen: map[string]bool{}, window: browser.New(browser.Config{
		Dir: filepath.Join(work, "window"), Localhost: s.BrowserLocalhost, Internet: s.BrowserInternet, Log: host.Log, Screen: r.Screen, Helper: r.Self,
		Closed: append([]string{r.Store.Folder}, job.Folders...),
		Ask: func(ctx context.Context, website string) (bool, error) {
			return host.Ask(ctx, protocol.AskedBrowserInternet, website, job.Folders[0])
		},
	})}
}

func (p *page) attach(s browser.Server) { p.window.Attach(s) }

func (p *page) detach() {
	p.host.Page(nil)
	p.window.Detach()
}

// said finds what the person said in a result of listen. CloudReady writes "<" in their words in another way, and what else comes from there has other
// names, so nothing else looks like this.
var said = regexp.MustCompile(`<message [^<>]*\bid="([^"<>]+)"`)

// heard looks for new messages of the person. The result of a tool comes from Claude Code itself: neither a command nor the model can make one up.
func (p *page) heard(content jsontext.Value) {
	var texts []string
	var blocks []struct {
		Text string `json:"text"`
	}
	var one string
	if json.Unmarshal(content, &one) == nil {
		texts = append(texts, one)
	} else if json.Unmarshal(content, &blocks) == nil {
		for _, b := range blocks {
			texts = append(texts, b.Text)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, text := range texts {
		for _, m := range said.FindAllStringSubmatch(text, -1) {
			if !p.seen[m[1]] {
				p.seen[m[1]] = true
				p.window.Heard()
			}
		}
	}
}

func (s *session) wantedPage(input jsontext.Value) (port int, err error) {
	if s.page == nil {
		return 0, errors.New("there is no tool \"" + showPage + "\"")
	}
	var w struct {
		Port *int `json:"port"`
	}
	if err := json.Unmarshal(input, &w, json.RejectUnknownMembers(true)); err != nil || w.Port == nil {
		return 0, errors.New("this tool takes the number of a port, and nothing else")
	}
	return *w.Port, nil
}

func (s *session) show(input jsontext.Value) (string, error) {
	port, err := s.wantedPage(input)
	if err != nil {
		return "", err
	}
	text, err := s.page.window.Show(port)
	if s.page.window.Asked() {
		s.host.Page(s.page.window.Open)
	}
	return text, err
}
