package claude

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/fake"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

// windows gives the process ids of the sandboxes of windows of this test.
func (r *try) windows() (all []string) {
	list, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, f := range list {
		data, _ := os.ReadFile(f)
		if strings.HasPrefix(string(data), "bwrap\x00") || strings.HasPrefix(string(data), "/usr/bin/bwrap\x00") {
			if parent, _ := os.ReadFile(filepath.Join(filepath.Dir(f), "status")); strings.Contains(string(data), r.home) && strings.Contains(string(data), "guarded-browser") &&
				strings.Contains(string(parent), fmt.Sprintf("PPid:\t%d\n", os.Getpid())) {
				all = append(all, filepath.Base(filepath.Dir(f)))
			}
		}
	}
	return all
}

// A real browser shows the page of an agent in a real sandbox. Only Claude Code is another one.
func TestAnAgentShowsAPage(t *testing.T) {
	if !fake.InWorld() {
		if p := sandbox.Problems(t.Context()); len(p) > 0 {
			leaveOut(t, fmt.Sprint(p))
		}
		if !fake.Possible() {
			fake.LeaveOut(t, "bwrap or unshare doesn't work here")
		}
		dir := filepath.Dir(pretend)
		if fake.World([]string{dir, filepath.Dir(self)}, map[string]string{"GROUND_CONTROL_TEST_BUILT": dir, "GROUND_CONTROL_TEST_SELF": self}, "-test.run=^TestAnAgentShowsAPage$", "-test.timeout=5m", "-test.v="+fmt.Sprint(testing.Verbose())) != 0 {
			t.Error("it failed in the world of the tests")
		}
		return
	}
	for _, internet := range []protocol.Permission{protocol.Never, protocol.Listed, protocol.Allow} {
		t.Run(string(internet), func(t *testing.T) {
			r := computer(t, true)
			screen := fake.Screen(t)
			if _, err := os.Stat("/opt/google/chrome/chrome"); err != nil {
				fake.LeaveOut(t, "Google Chrome isn't here")
			}
			r.job.Settings.BrowserLocalhost, r.job.Settings.Permissions.Internet = settings.OwnPorts, internet
			r.runner.Screen = func() []string { return screen }
			r.start()
			port := 0
			fmt.Sscanf(strings.TrimSpace(r.run("echo $GROUND_CONTROL_PORTS")), "%d", &port)
			r.run(fmt.Sprintf("echo '<title>x</title>hello' > index.html; python3 -m http.server --bind 127.0.0.1 %d >server.log 2>&1 & sleep 1", port))
			show := func() (string, bool) { return r.tool(showPage, map[string]any{"port": port}) }
			loads := func() int {
				data, _ := os.ReadFile(filepath.Join(r.folder, "server.log"))
				return strings.Count(string(data), "GET / ")
			}
			for range 10 {
				if text, ok := show(); !ok {
					t.Fatal(text, r.logged())
				}
			}
			r.eventually("the page is loaded", func() bool { return loads() > 0 })
			if n := len(r.windows()); n != 1 || loads() != 1 {
				t.Errorf("%d windows, loaded %d times", n, loads())
			}

			// Nobody else on this computer gets at the page, unless the agent has the internet
			_, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
			if (err == nil) != (internet == protocol.Allow) {
				t.Error("open on this computer:", err)
			}

			// Its commands can't get at the window
			for _, command := range []string{
				"ls " + r.runner.folder(), "ls /tmp/.X11-unix/*", "echo $DISPLAY$WAYLAND_DISPLAY$XAUTHORITY | grep .", "pgrep -f guarded-browser", "pgrep chrome",
				"kill -9 " + r.windows()[0], "curl -sS -m 2 http://127.0.0.1:48124/", "ls /run/user/" + fmt.Sprint(os.Getuid()),
				fmt.Sprintf(`python3 -c "import socket; socket.socket(socket.AF_UNIX).connect('\0/tmp/.X11-unix/X%s')"`, strings.TrimPrefix(screen[0], "DISPLAY=:")),
			} {
				if out := r.run(command); !strings.Contains(out, "FAILED") {
					t.Errorf("%s: %s", command, out)
				}
			}

			// The person closes it. The agent can't open it again until they write
			exec.Command("kill", "-9", r.windows()[0]).Run()
			r.eventually("it is gone", func() bool { return len(r.windows()) == 0 })
			r.eventually("that was noticed", func() bool { _, ok := show(); return !ok })
			closed := func() {
				t.Helper()
				if text, ok := show(); ok || !strings.Contains(text, "the person closed the window") || len(r.windows()) != 0 {
					t.Error(text)
				}
			}
			closed()
			r.says(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": "l1", "name": listen},
				map[string]any{"type": "tool_use", "id": "b1", "name": "Bash"}, map[string]any{"type": "text", "text": `<message id="fake0">`}}}})
			r.says(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "b1", "content": `<message id="fake">`}}}})
			closed()
			r.says(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "l1",
				"content": []any{map[string]any{"type": "text", "text": `<message type="text" id="m1">Show me</message>`}}}}}})
			if text, ok := show(); !ok || len(r.windows()) != 1 {
				t.Error(text, r.logged())
			}

			if opened, _ := fake.Desktop(t); opened != "" {
				t.Error("a link was given to another program: ", opened)
			}
			r.stop()
			r.ends()
			if n := len(r.windows()); n != 0 {
				t.Error("windows stayed:", n)
			}
			if _, err := os.Stat(r.runner.folder()); err == nil {
				t.Error("files stayed")
			}
		})
	}
}

func TestRefusedWebsiteIsOffered(t *testing.T) {
	r := computer(t, true)
	r.job.Settings.Permissions.Internet = protocol.Listed
	r.start()
	r.run("curl -sS -m 5 https://not-listed.example/")
	r.eventually("the menu has it", func() bool {
		r.host.mu.Lock()
		defer r.host.mu.Unlock()
		return len(r.host.refused) == 1 && r.host.refused[0] == "not-listed.example"
	})
}
