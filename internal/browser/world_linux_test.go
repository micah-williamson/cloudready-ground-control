package browser

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/fake"
)

// All tests of this package run in the world of fake. Where that isn't possible, those that need it are left out: see screen.
func TestMain(m *testing.M) {
	if fake.InWorld() {
		os.Exit(fake.Live(m.Run))
	}
	if exec.Command("bwrap", "--unshare-all", "--ro-bind", "/", "/", "true").Run() != nil {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "gc-window-")
	if err != nil {
		panic(err)
	}
	helper := filepath.Join(dir, "helper")
	build := exec.Command("go", "build", "-o", helper, "./testdata/helper")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := fake.World(dir, map[string]string{"GROUND_CONTROL_TEST_HELPER": helper}, os.Args[1:]...)
	os.RemoveAll(dir)
	os.Exit(code)
}

// The stand-ins notice what they are there for, and nothing of the real desktop is here.
func TestTheWorld(t *testing.T) {
	if !fake.InWorld() {
		fake.LeaveOut(t, "bwrap doesn't work here")
	}
	before, busBefore := fake.Desktop(t)
	for _, command := range []string{"xdg-open mailto:one", "gio open mailto:two", "gdbus call --session --dest org.freedesktop.portal.Desktop --object-path /org/freedesktop/portal/desktop " +
		"--method org.freedesktop.portal.OpenURI.OpenURI '' mailto:three '@a{sv} {}'"} {
		if _, err := exec.LookPath(strings.Fields(command)[0]); err != nil {
			continue
		}
		if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", command, err, out)
		}
		link := command[strings.Index(command, "mailto:"):]
		link, _, _ = strings.Cut(link, " ")
		if now, _ := fake.Desktop(t); !strings.Contains(strings.TrimPrefix(now, before), link) {
			t.Errorf("%s wasn't noticed", command)
		}
	}
	if _, now := fake.Desktop(t); now == busBefore {
		t.Error("the watcher of the bus noticed nothing")
	}
	sockets, _ := os.ReadFile("/proc/net/unix")
	if strings.Contains(string(sockets), "@") {
		t.Errorf("there are sockets of others: %s", sockets)
	}
	devices, _ := net.Interfaces()
	for _, d := range devices {
		if !slices.Contains([]string{"lo", "nowhere", "nobody"}, d.Name) {
			t.Error("there is a network", d)
		}
	}
}

// A link to another program would take data along. The browser doesn't open it, and the program isn't there.
func TestLinksToOtherPrograms(t *testing.T) {
	l := &logs{}
	c := config(t, l)
	opened, bus := fake.Desktop(t)
	for _, scheme := range []string{"mailto:x@example.com?body=", "tel:1", "sms:1?body=", "ssh://example.com/", "vscode://file/", "nobody-knows-this:", "intent://x/"} {
		s := &site{}
		port := serve(t, s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<iframe src="`+scheme+`SECRET"></iframe><a id=a href="`+scheme+`SECRET">x</a><script>
				setTimeout(() => a.click(), 200); setTimeout(() => window.open(a.href), 400); setTimeout(() => location.href = a.href, 600)</script>`)
		}))
		b := New(c)
		b.Attach(s)
		if text, err := b.Show(port); err != nil {
			t.Fatal(text, err, l.text())
		}
		time.Sleep(2 * time.Second)
		if got := inWindow(t, b, "''+[!!document.querySelector('iframe'), location.protocol]"); got != "true,http:" && !strings.Contains(got, "chrome-error") {
			t.Errorf("%s: the page is %q", scheme, got)
		}
		b.Detach()
	}
	if opened2, bus2 := fake.Desktop(t); opened2 != opened || bus2 != bus {
		t.Errorf("the desktop was reached: %q %q", strings.TrimPrefix(opened2, opened), strings.TrimPrefix(bus2, bus))
	}
}
