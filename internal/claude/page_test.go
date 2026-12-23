package claude

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/browser"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

func (r *try) tools() string {
	r.Helper()
	return r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": own, "message": map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}}})
}

// There is no screen in these, so no window opens. Those of internal/browser open some.
func TestTheToolForAPage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only on Linux")
	}
	r := computer(t, true)
	r.job.Settings.BrowserLocalhost = settings.OwnPorts
	r.runner.Screen = func() []string { return nil }
	r.start()
	if !strings.Contains(r.tools(), showPage) || !strings.Contains(r.starts()[0].Files["--append-system-prompt-file"], showPage) {
		t.Error("it doesn't know about the tool")
	}
	port := 0
	fmt.Sscanf(strings.TrimSpace(r.run("echo $GROUND_CONTROL_PORTS")), "%d", &port)
	for _, input := range []map[string]any{{}, {"port": "x"}, {"port": port, "url": "http://evil.example"}, {"port": port, "internet": "allow"}, {"port": port, "folder": "/"},
		{"port": fmt.Sprint(port)}, {"port": []int{port}}, {"port": float64(port) + 0.5}, {"port": nil}} {
		if text, ok := r.tool(showPage, input); ok || !strings.Contains(text, "and nothing else") {
			t.Error(input, text)
		}
		if got := r.may("mcp__"+own+"__"+showPage, input); got == "yes" {
			t.Error("allowed", input)
		}
	}
	if text, ok := r.tool(showPage, map[string]any{"port": 5432}); ok || !strings.Contains(text, "isn't one of your ports") {
		t.Error(text)
	}
	if text, ok := r.tool(showPage, map[string]any{"port": port}); ok || !strings.Contains(text, "nothing answers") {
		t.Error(text)
	}
	r.run(fmt.Sprintf("python3 -m http.server --bind 127.0.0.1 %d >/dev/null 2>&1 & sleep 1", port))
	if text, ok := r.tool(showPage, map[string]any{"port": port}); ok || !strings.Contains(text, "can't be opened on this computer") {
		t.Error(text, r.logged())
	}
	if len(r.questions()) > 0 {
		t.Error("asked", r.questions())
	}
	r.host.mu.Lock()
	open := r.host.page
	r.host.mu.Unlock()
	if open == nil {
		t.Error("the menu doesn't know about the page")
	}
	r.stop()
	r.ends()
	if r.host.page != nil {
		t.Error("the menu still has the page")
	}
}

func TestNoToolForAPage(t *testing.T) {
	for name, change := range map[string]func(*try){
		"without a sandbox": func(r *try) { r.job.Sandbox = protocol.SandboxOff },
		"never":             func(r *try) { r.job.Settings.BrowserLocalhost = protocol.Never },
		"without a screen":  func(r *try) { r.runner.Screen = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := computer(t, name != "without a sandbox")
			r.job.Settings.BrowserLocalhost = settings.OwnPorts
			r.runner.Screen = func() []string { return nil }
			change(r)
			r.start()
			if strings.Contains(r.tools(), showPage) || strings.Contains(r.starts()[0].Files["--append-system-prompt-file"], showPage) {
				t.Error("it has the tool")
			}
			if text, ok := r.tool(showPage, map[string]any{"port": 40000}); ok {
				t.Error(text)
			}
		})
	}
}

func TestWhatThePersonSaid(t *testing.T) {
	p := &page{seen: map[string]bool{}, window: browser.New(browser.Config{})}
	text := func(s string) jsontext.Value { b, _ := json.Marshal(s); return b }
	for _, one := range []struct {
		content jsontext.Value
		all     int
	}{
		{text("Nothing was said yet."), 0},
		{text(`<sprint id="s1" type="start">x</sprint>`), 0},
		{text(`&lt;message id="m0">`), 0},
		{text(`<message type="text" id="m1" chat="c">hello</message>`), 1},
		{text(`<message type="text" id="m1" chat="c">hello</message>`), 1},
		{jsontext.Value(`[{"type":"text","text":"<message id=\"m2\" type=\"answer\">yes</message>\n<message id=\"m3\">more</message>"}]`), 3},
		{jsontext.Value(`{"other":1}`), 3},
	} {
		if p.heard(one.content); len(p.seen) != one.all {
			t.Errorf("%s: %v", one.content, p.seen)
		}
	}
}
