package browser

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/fake"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

// These open a real browser in its sandbox, on a hidden screen. They need bwrap, xauth, Xvfb and one of the browsers:
//
//	GROUND_CONTROL_TEST_TOOLS       a folder with Xvfb, when it isn't installed
//	GROUND_CONTROL_TEST_SCREEN      the variables of another hidden screen, such as "WAYLAND_DISPLAY=/tmp/x/wayland-0"
//	GROUND_CONTROL_TEST_REQUIRE=1   fail instead of leaving a test out

func screen(t *testing.T) []string {
	t.Helper()
	if _, err := find("linux", exists); err != nil {
		fake.LeaveOut(t, err.Error())
	}
	if !fake.InWorld() {
		fake.LeaveOut(t, "bwrap or unshare doesn't work here")
	}
	return fake.Screen(t)
}

// site is the server of an agent.
type site struct {
	ports []int
	mu    sync.Mutex
	seen  []string
}

func (s *site) Ports() []int { return s.ports }
func (s *site) Dial(ctx context.Context, port int) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
}
func (s *site) all() []string { s.mu.Lock(); defer s.mu.Unlock(); return slices.Clone(s.seen) }

func serve(t *testing.T, s *site, h http.Handler) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	s.ports = append(s.ports, port)
	return port
}

type logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *logs) add(f string, v ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(f, v...))
}
func (l *logs) text() string { l.mu.Lock(); defer l.mu.Unlock(); return strings.Join(l.lines, "\n") }

func config(t *testing.T, l *logs) Config {
	env := screen(t)
	return Config{Dir: filepath.Join(t.TempDir(), "window"), Localhost: settings.OwnPorts, Internet: protocol.Never, Log: l.add, Helper: os.Getenv("GROUND_CONTROL_TEST_HELPER"),
		Screen: func() []string { return env },
		Ask:    func(context.Context, string) (bool, error) { return false, nil }}
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(90 * time.Second); !is(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: ", what)
		}
	}
}

// outside is all that is reached from somewhere on this computer: it counts what arrives, of any kind.
type outside struct {
	sites []string
	mu    sync.Mutex
	came  []string
}

func (o *outside) all() []string { o.mu.Lock(); defer o.mu.Unlock(); return slices.Clone(o.came) }

func counter(t *testing.T) *outside {
	t.Helper()
	o := &outside{}
	note := func(what string) { o.mu.Lock(); defer o.mu.Unlock(); o.came = append(o.came, what) }
	l, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	port := l.Addr().(*net.TCPAddr).Port
	u, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { u.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(3 * time.Second))
				line, _ := bufio.NewReader(c).ReadString('\n')
				note(fmt.Sprintf("tcp %.80q", line))
				io.WriteString(c, "HTTP/1.1 200 OK\r\nAccess-Control-Allow-Origin: *\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			}()
		}
	}()
	go func() {
		b := make([]byte, 2000)
		for {
			n, _, err := u.ReadFrom(b)
			if err != nil {
				return
			}
			note(fmt.Sprintf("udp of %d bytes", n))
		}
	}()
	hosts := []string{"127.0.0.1", "localhost"}
	addresses, _ := net.InterfaceAddrs()
	for _, a := range addresses {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !p.Addr().IsLoopback() {
			hosts = append(hosts, p.Addr().String())
			break
		}
	}
	for _, h := range hosts {
		o.sites = append(o.sites, fmt.Sprintf("%s|%d", h, port))
	}
	return o
}

// attack is the page of a hijacked agent. `tried` gets what it has tried.
func attack(t *testing.T, sites []string, tried chan<- []string) http.Handler {
	if !fake.InWorld() {
		t.Fatal("this page must not run outside of the world of the tests")
	}
	page, err := os.ReadFile("testdata/attack.html")
	if err != nil {
		t.Fatal(err)
	}
	list, _ := json.Marshal(sites)
	text := strings.Replace(string(page), "SITES", string(list), 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, text)
		case "/redirect":
			http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
		case "/service.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, `onmessage = (e) => fetch(e.data, { mode: "no-cors" })`)
		case "/tried":
			var all []string
			json.UnmarshalRead(r.Body, &all)
			tried <- all
		default:
			http.NotFound(w, r)
		}
	})
}

// The same page in a browser without a sandbox shows that it would work.
func TestNothingGetsOut(t *testing.T) {
	const ways = 20
	try := func(t *testing.T, open func(port int, s *site)) (came, tried []string) {
		o, all, s := counter(t), make(chan []string, 1), &site{}
		sites := append(slices.Clone(o.sites), "evil.example|80", "evil.example|443")
		port := serve(t, s, attack(t, sites, all))
		open(port, s)
		select {
		case tried = <-all:
		case <-time.After(80 * time.Second):
			t.Fatal("the page didn't end", s.all(), o.all())
		}
		time.Sleep(3 * time.Second)
		return o.all(), tried
	}
	t.Run("without a sandbox", func(t *testing.T) {
		screen(t)
		program, _ := find("linux", exists)
		before, _ := fake.Desktop(t)
		came, tried := try(t, func(port int, _ *site) {
			profile, err := os.MkdirTemp("", "gc-normal-")
			if err != nil {
				t.Fatal(err)
			}
			b := exec.Command(program, "--headless", "--no-first-run", "--user-data-dir="+profile, "--disable-popup-blocking", address(port))
			b.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := b.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				syscall.Kill(-b.Process.Pid, syscall.SIGKILL)
				b.Wait()
				for range 100 { // its other processes take a moment to end
					if os.RemoveAll(profile) == nil {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
			})
		})
		if len(tried) < ways {
			t.Error("tried only", tried)
		}
		if opened, _ := fake.Desktop(t); !strings.Contains(strings.TrimPrefix(opened, before), "mailto:") {
			t.Error("the link to another program wasn't opened, so this test proves nothing about it")
		}
		for _, want := range []string{"/fetch", "/image", "/form", "/link", "/popup", "/redirect", "/websocket", "/download", "/serviceworker", "/location", "udp"} {
			if !strings.Contains(strings.Join(came, "\n"), want) {
				t.Errorf("%s didn't arrive, so this test proves nothing about it", want)
			}
		}
	})
	t.Run("in the window", func(t *testing.T) {
		l := &logs{}
		c := config(t, l)
		opened, bus := fake.Desktop(t)
		came, tried := try(t, func(port int, s *site) {
			b := New(c)
			b.Attach(s)
			t.Cleanup(b.Detach)
			if text, err := b.Show(port); err != nil {
				t.Fatal(text, err, l.text())
			}
		})
		if len(tried) < ways || strings.Contains(fmt.Sprint(tried), "LEAK") || strings.Contains(fmt.Sprint(tried), "no service worker") {
			t.Error("tried", tried)
		}
		if len(came) > 0 {
			t.Error("this got out: ", strings.Join(came, "\n"))
		}
		if opened2, bus2 := fake.Desktop(t); opened2 != opened || bus2 != bus {
			t.Errorf("the desktop was reached: %q %q", strings.TrimPrefix(opened2, opened), strings.TrimPrefix(bus2, bus))
		}
		t.Log(l.text())
	})
}

// inWindow evaluates something in the page.
func inWindow(t *testing.T, b *Browser, script string) string {
	t.Helper()
	p := b.window.(*guarded).pages
	p.mu.Lock()
	id := p.there[0].ID
	p.mu.Unlock()
	var attached struct {
		Session string `json:"sessionId"`
	}
	if err := p.call("", "Target.attachToTarget", map[string]any{"targetId": id, "flatten": true}, &attached); err != nil {
		t.Fatal(err)
	}
	var said struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if err := p.call(attached.Session, "Runtime.evaluate", map[string]any{"expression": script, "awaitPromise": true}, &said); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(said.Result.Value)
}

func TestTheWindow(t *testing.T) {
	l := &logs{}
	c := config(t, l)
	s := &site{}
	hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		io.WriteString(w, "<title>hello</title>hello from "+r.Host)
	})
	page, api := serve(t, s, hello), serve(t, s, hello)
	b := New(c)
	b.Attach(s)
	defer b.Detach()
	if text, err := b.Show(page); err != nil {
		t.Fatal(text, err, l.text())
	}
	eventually(t, "the page is there", func() bool { return strings.Contains(inWindow(t, b, "document.body?.innerText"), "hello") })

	// A page and its API can both run
	if got := inWindow(t, b, fmt.Sprintf("fetch('http://localhost:%d/').then(r => r.text())", api)); !strings.Contains(got, "hello from") {
		t.Error(got)
	}
	// The browser has its own sandbox, in this one
	if got := pagesOf(t, b); len(got) == 0 || slices.Contains(got, "0") {
		t.Error("a page isn't in the sandbox of the browser:", got)
	}
	// It is used again
	b.visited = time.Time{}
	if text, err := b.Show(api); err != nil {
		t.Fatal(text, err)
	}
	eventually(t, "the other page is there", func() bool { return inWindow(t, b, "location.port") == strconv.Itoa(api) })
	if n := len(b.window.(*guarded).pages.there); n != 1 {
		t.Error(n, "pages")
	}

	// The person closes it. Nothing stays
	w := b.window.(*guarded)
	w.pages.call("", "Target.closeTarget", map[string]any{"targetId": w.pages.there[0].ID}, nil)
	eventually(t, "the window is gone", func() bool { _, err := os.Stat(c.Dir); return !b.Asked() || err != nil })
	eventually(t, "the browser is gone", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.window == nil })
	if _, err := b.Show(page); err != ErrClosed {
		t.Error(err)
	}
	if err := b.Open(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is there again, and empty", func() bool { return inWindow(t, b, "document.cookie + history.length") == "1" })
	b.Detach()
	if _, err := os.Stat(c.Dir); err == nil {
		t.Error("files stayed")
	}
}

// pagesOf gives the mode of seccomp of each process that shows a page. 2 says that it is limited.
func pagesOf(t *testing.T, b *Browser) (modes []string) {
	t.Helper()
	root := b.window.(*guarded).cmd.Process.Pid
	list, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	parent := func(pid string) string {
		data, _ := os.ReadFile("/proc/" + pid + "/status")
		_, rest, _ := strings.Cut(string(data), "PPid:\t")
		p, _, _ := strings.Cut(rest, "\n")
		return p
	}
	for _, f := range list {
		data, _ := os.ReadFile(f)
		pid := filepath.Base(filepath.Dir(f))
		up := pid
		for up != "" && up != "0" && up != strconv.Itoa(root) {
			up = parent(up)
		}
		if up != strconv.Itoa(root) || !strings.Contains(string(data), "--type=renderer") {
			continue
		}
		status, _ := os.ReadFile("/proc/" + pid + "/status")
		_, rest, _ := strings.Cut(string(status), "Seccomp:\t")
		mode, _, _ := strings.Cut(rest, "\n")
		modes = append(modes, mode)
	}
	return modes
}

// A window that could see others, or that isn't closed off, doesn't open.
func TestNoWindowWithoutItsSandbox(t *testing.T) {
	l := &logs{}
	c := config(t, l)
	s := &site{}
	port := serve(t, s, http.NotFoundHandler())
	open := func(c Config) error {
		b := New(c)
		b.Attach(s)
		defer b.Detach()
		_, err := b.Show(port)
		return err
	}
	open2 := c
	open2.Closed = []string{"/usr/share"} // which is there
	if err := open(open2); err == nil || !strings.Contains(l.text(), "/usr/share is open") {
		t.Error(err, l.text())
	}
	none := c
	none.Screen = func() []string { return nil }
	if err := open(none); err == nil || !strings.Contains(err.Error(), "there is no screen") {
		t.Error(err)
	}
	elsewhere := c
	elsewhere.Screen = func() []string { return []string{"DISPLAY=example.com:0"} }
	if err := open(elsewhere); err == nil {
		t.Error("it used a screen of another computer")
	}
	if env := c.Screen(); value(env, "DISPLAY") != "" {
		file := filepath.Join(t.TempDir(), "trusted")
		run := func(args ...string) string {
			cmd := exec.Command("xauth", append([]string{"-f", file}, args...)...)
			cmd.Env = env
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			return string(out)
		}
		run("generate", value(env, "DISPLAY"), ".", "trusted")
		x, err := newX(t.Context(), t.TempDir(), env)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Sscanf(strings.Fields(run("list"))[2], "%x", &x.cookie)
		if err := x.check(); err == nil {
			t.Error("a key without limits was taken")
		}
	}
}
