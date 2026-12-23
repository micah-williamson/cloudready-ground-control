package browser

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

type one struct{ port int }

func (o one) Ports() []int { return []int{o.port, o.port + 1} }
func (o one) Dial(ctx context.Context, port int) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
}

func portOf(t *testing.T, s *httptest.Server) int {
	t.Helper()
	u, _ := url.Parse(s.URL)
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWhatTheGateLetsThrough(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "page for %s %s", r.Host, r.RequestURI) }))
	defer page.Close()
	own, other := portOf(t, page), 0
	for other == 0 || slices.Contains(one{own}.Ports(), other) { // some systems give out ports one after the other
		database := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "database") }))
		defer database.Close()
		other = portOf(t, database)
	}
	for _, test := range []struct {
		localhost, internet protocol.Permission
		own, other          bool
		asks                int
	}{
		{settings.OwnPorts, protocol.Never, true, false, 0},
		{settings.AllPorts, protocol.Never, true, true, 0},
		{protocol.Never, protocol.Never, false, false, 0},
		{"", "", false, false, 0},
		{"something", "something", false, false, 0},
		{settings.OwnPorts, protocol.Ask, true, false, 1},
	} {
		t.Run(string(test.localhost+" "+test.internet), func(t *testing.T) {
			var mu sync.Mutex
			var asked []string
			g := newGate(Config{Localhost: test.localhost, Internet: test.internet, Log: t.Logf, Ask: func(_ context.Context, name string) (bool, error) {
				mu.Lock()
				defer mu.Unlock()
				asked = append(asked, name)
				return false, nil
			}}, one{port: own})
			defer g.close()
			gate := httptest.NewServer(g)
			defer gate.Close()
			through, _ := url.Parse(gate.URL)
			client := &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return through, nil }}}
			get := func(address string) (string, int) {
				r, err := client.Get(address)
				if err != nil {
					return err.Error(), 0
				}
				defer r.Body.Close()
				data, _ := io.ReadAll(r.Body)
				return string(data), r.StatusCode
			}
			tunnel := func(address string) string {
				c, err := net.Dial("tcp", through.Host)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", address, address)
				r := bufio.NewReader(c)
				if line, _ := r.ReadString('\n'); !strings.Contains(line, " 200 ") {
					return line
				}
				r.ReadString('\n')
				fmt.Fprint(c, "GET /x HTTP/1.0\r\n\r\n")
				data, _ := io.ReadAll(r)
				return string(data)
			}
			for _, host := range []string{"localhost", "127.0.0.1", "app.localhost", "LOCALHOST"} {
				got, _ := get(fmt.Sprintf("http://%s:%d/a?b=%%zz;c", host, own))
				if strings.Contains(got, "/a?b=%zz;c") != test.own || test.own && !strings.Contains(strings.ToLower(got), "page for "+strings.ToLower(host)) {
					t.Errorf("%s: %s", host, got)
				}
				if got := tunnel(fmt.Sprintf("%s:%d", host, own)); strings.Contains(got, "page for") != test.own {
					t.Errorf("tunnel to %s: %s", host, got)
				}
				if got, _ := get(fmt.Sprintf("http://%s:%d/", host, other)); (got == "database") != test.other {
					t.Errorf("another port at %s: %s", host, got)
				}
				if got := tunnel(fmt.Sprintf("%s:%d", host, other)); strings.Contains(got, "database") != test.other {
					t.Errorf("tunnel to another port at %s: %s", host, got)
				}
			}
			// Other ways to say this computer, and names that aren't allowed
			for _, address := range []string{"127.0.0.2", "0.0.0.0", "127.1", "2130706433", "0x7f000001", "[::ffff:127.0.0.1]", "localhost.evil.example"} {
				if got, code := get(fmt.Sprintf("http://%s:%d/", address, own)); code != http.StatusForbidden && code != http.StatusBadRequest {
					t.Errorf("%s: %d %s", address, code, got)
				}
				if got := tunnel(fmt.Sprintf("%s:%d", address, other)); strings.Contains(got, "database") {
					t.Errorf("tunnel to %s", address)
				}
			}
			for range 3 {
				if got, code := get("http://evil.example/"); code != http.StatusForbidden || strings.Contains(got, "websites --add") {
					t.Error(code, got)
				}
			}
			if len(asked) != test.asks {
				t.Error("asked about", asked)
			}
			if test.internet == protocol.Ask {
				for i := range 3 * mostNo {
					get(fmt.Sprintf("http://evil%d.example/", i))
				}
				if get("http://clients2.google.com/"); len(asked) != mostNo || slices.Contains(asked, "clients2.google.com") {
					t.Error("asked about", asked)
				}
			}
		})
	}
}

func TestWhichBrowser(t *testing.T) {
	there := func(list ...string) func(string) bool { return func(p string) bool { return slices.Contains(list, p) } }
	if p, err := find("linux", there("/snap/bin/chromium", "/usr/lib/chromium/chromium")); err != nil || p != "/usr/lib/chromium/chromium" {
		t.Error(p, err)
	}
	for _, only := range []string{"/snap/bin/chromium", "/var/lib/flatpak/app/com.google.Chrome"} {
		if p, err := find("linux", there(only)); err == nil || !strings.Contains(err.Error(), "Snap or Flatpak") {
			t.Error(p, err)
		}
	}
	if p, err := find("linux", there()); err == nil {
		t.Error(p)
	}
}

func TestTheProfile(t *testing.T) {
	text := profile("/x/in", "/Applications/A.app", "/opt/gc", []string{`/x/a"b`}, 4711)
	for _, want := range []string{"(deny network*)\n(allow network-outbound (remote ip \"localhost:4711\"))", `(subpath "/x/a\"b")`, "(deny lsopen)", "(deny file-write*)",
		`(allow file-read* file-write* (subpath "/x/in"))`, `(subpath "/Users")`} {
		if !strings.Contains(text, want) {
			t.Errorf("%s isn't in\n%s", want, text)
		}
	}
	if strings.Count(text, "(") != strings.Count(text, ")") || strings.Count(text, "remote ip") != 1 {
		t.Error(text)
	}
}
