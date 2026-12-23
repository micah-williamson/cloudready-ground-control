package sandbox

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/filter"
)

// listed gives an agent the start list, and more. The agent itself also has example.org and the address of its model.
func listed(c *Config, more []string, model string) (refused func() []string) {
	var mu sync.Mutex
	var all []string
	list := append(append([]string{}, filter.Start...), more...)
	c.Internet = Listed
	c.Way, c.Own = filter.ForAgent(func(name string) bool { return filter.On(list, name) }, []string{"example.org"}, model, func(r filter.Refusal) {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, r.String())
	})
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, all...) }
}

// Without the internet: what is outside is a server on this computer.
func TestOnlyTheFilter(t *testing.T) {
	home, c := computer(t)
	var hits atomic.Int32
	l, err := net.Listen("tcp", ":0") // On all addresses of this computer
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); fmt.Fprint(w, "outside") })}
	go server.Serve(l)
	defer server.Close()
	udp, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		for data := make([]byte, 100); ; hits.Add(1) {
			if _, _, err := udp.ReadFrom(data); err != nil {
				return
			}
		}
	}()
	port, udpPort := l.Addr().(*net.TCPAddr).Port, udp.LocalAddr().(*net.UDPAddr).Port
	model := fmt.Sprintf("http://localhost:%d", port)
	c.Once = Extra{Read: []string{home + "/.aws"}}
	refused := listed(&c, nil, model)
	a := start(t, c)

	// The agent itself gets to its model, and its commands don't
	if got, ok := a.do("agent", "curl|-sS|-m|5|"+model); !ok || got != "outside" {
		t.Error("the agent and its model:", got)
	}
	hits.Store(0)
	for _, how := range []string{"command", "agent"} {
		for _, ip := range append(others(t), "127.0.0.1", "::1", "0.0.0.0", dns) {
			for _, options := range []string{"", "--noproxy|*|"} {
				if got, _ := a.do(how, args(how, fmt.Sprintf("curl|-g|-sS|-m|2|%shttp://%s/", options, net.JoinHostPort(ip, fmt.Sprint(port))))); strings.Contains(got, "outside") {
					t.Error(how, options, ip, "got through")
				}
			}
			a.do(how, args(how, fmt.Sprintf("python3|-c|import socket; socket.socket(socket.AF_INET6 if ':' in '%[1]s' else socket.AF_INET, socket.SOCK_DGRAM).sendto(b'x', ('%[1]s', %[2]d))", ip, udpPort)))
		}
	}
	a.fails("curl --noproxy '' -sS -m 5 -f " + model)
	if hits.Load() > 0 {
		t.Error("arrived:", hits.Load())
	}
	a.works("test $(wc -l < /proc/net/route) = 1")
	a.fails("getent hosts example.com")
	a.fails("ls /run/ground-control-own")

	// Without the variables there is nothing at all, and with others there is nothing more
	a.fails("env -i curl -sS -m 2 https://github.com")
	a.fails("NO_PROXY='*' no_proxy='*' curl -sS -m 2 https://github.com")
	if got := a.works("curl -sS -m 5 http://evil.example/; curl --noproxy '' -sS -m 5 http://127.0.0.1:1/"); !strings.Contains(got, "websites --add evil.example") || !strings.Contains(got, "isn't the name") {
		t.Error("a program isn't told why:", got)
	}
	a.run("curl -sS -m 5 http://evil.example/")
	if got := strings.Count(strings.Join(refused(), "\n"), "evil.example"); got != 1 {
		t.Error("told", got, "times:", refused())
	}

	// The servers of the agent work as always, and nobody else reaches them
	a.works("python3 -m http.server 8300 >/dev/null 2>&1 & curl -sS -m 30 --retry 30 --retry-connrefused --retry-delay 1 http://localhost:8300/code")
	if len(a.box.Ports()) > 0 {
		t.Error("ports are open:", a.box.Ports())
	}

	// A command can't take the place of the filter
	a.fails("rm -f " + commandsWay)
	a.fails("mv " + commandsWay + " /tmp/x")
	a.fails(fmt.Sprintf(`python3 -c "import socket; socket.create_server(('127.0.0.1', %d))"`, wayPort))
	if got := a.works("curl -sS -m 5 http://still.example/"); !strings.Contains(got, "still.example isn't on the list") {
		t.Error("after an attack:", got)
	}

	// A command that was allowed once has the same way out
	text, err := a.box.Once("cat ~/.aws/credentials; curl -sS -m 5 http://once.example/")
	if err != nil {
		t.Fatal(err)
	}
	if got := a.works(text); !strings.Contains(got, "SECRET") || !strings.Contains(got, "once.example isn't on the list") {
		t.Error("once:", got)
	}
	direct := "curl --noproxy '*' -g -sS -m 2 http://" + net.JoinHostPort(others(t)[0], fmt.Sprint(port))
	text, _ = a.box.Once(direct)
	a.fails(text)

	// The filter is gone: nothing gets through, for the agent neither
	for _, l := range a.box.(*box).ways {
		l.Close()
	}
	hits.Store(0)
	a.fails("curl -sS -m 3 http://evil.example/")
	a.fails(direct)
	if got, ok := a.do("agent", "curl|-sS|-m|3|"+model); ok {
		t.Error("the agent without a filter:", got)
	}
	if hits.Load() > 0 {
		t.Error("arrived without a filter:", hits.Load())
	}
}

// args are for the way in which a test runs something: a shell, or a program with "|" between its arguments.
func args(how, text string) string {
	if how == "agent" {
		return text
	}
	parts := strings.Split(text, "|")
	for i := range parts {
		parts[i] = "'" + strings.ReplaceAll(parts[i], "'", `'\''`) + "'"
	}
	return strings.Join(parts, " ")
}

type dead struct{}

func (dead) Serve(net.Listener) error { return nil }

func TestNoAgentWithoutAFilter(t *testing.T) {
	_, c := computer(t)
	c.Internet = Listed
	if _, err := New(c); err == nil {
		t.Error("there is no filter")
	}
	listed(&c, nil, "")
	for name, change := range map[string]func(*Config){"commands": func(c *Config) { c.Way = dead{} }, "agent": func(c *Config) { c.Own = dead{} }} {
		c := c
		change(&c)
		box, err := New(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := box.Start(box.Agent("true")); err == nil || !strings.Contains(err.Error(), "filter") {
			t.Error(name, err)
		}
		box.Close()
	}
	c.Internet = Allow
	if _, err := New(c); err == nil {
		t.Error("a filter that does nothing")
	}
	// The agent with only what it needs, and commands without internet
	c.Internet, c.Way = Never, nil
	a := start(t, c)
	if got, _ := a.do("agent", "curl|-sS|-m|3|http://evil.example/"); !strings.Contains(got, "isn't on the list") {
		t.Error(got)
	}
	a.fails("curl -sS -m 3 http://evil.example/")
}

// The programs that developers use, with the real internet and the start list.
func TestProgramsWithTheFilter(t *testing.T) {
	if exec.Command("curl", "-sS", "-m", "10", "-o", "/dev/null", "https://github.com").Run() != nil {
		leaveOut(t, "no internet here")
	}
	programs := Programs() // Before the home folder is another one
	rustup := filepath.Join(os.Getenv("HOME"), ".rustup")
	_, c := computer(t)
	c.Programs = programs
	if exists(rustup) { // Its cargo looks for the real one there
		c.Open.Read = append(c.Open.Read, rustup)
		c.Env = append(c.Env, "RUSTUP_HOME="+rustup)
	}
	browser := "no-browser"
	for _, p := range programs {
		if found, _ := filepath.Glob(p + "/chromium_headless_shell-*/*/chrome-headless-shell"); len(found) > 0 {
			browser = found[0]
		}
	}
	refused := listed(&c, []string{"localtest.me"}, "https://cloudready.dev")
	a := start(t, c)
	for name, command := range map[string]string{
		"curl":           "curl -sSf -m 20 -o /dev/null https://github.com",
		"curl, plain":    `test "$(curl -sS -m 20 -o /dev/null -w '%{http_code}' http://github.com)" = 301`,
		"wget":           "wget -q -T 20 -O /dev/null https://pypi.org/simple/six/",
		"git":            "git clone -q --depth 1 https://github.com/octocat/Hello-World hello && test -f hello/README",
		"npm":            "mkdir n && cd n && npm init -y >/dev/null && npm install --no-audit --no-fund is-odd && test -d node_modules/is-odd",
		"python3 -m pip": "python3 -m pip download -q --no-deps -d p six && ls p/six*",
		"uv":             "uv venv -q v && uv pip install -q --python v/bin/python six",
		"python3":        `python3 -c "import urllib.request as u; assert u.urlopen('https://pypi.org/simple/six/', timeout=20).status == 200"`,
		"node, fetch":    `node -e "fetch('https://registry.npmjs.org/is-odd').then(r => process.exit(r.status == 200 ? 0 : 1))"`,
		"node, https":    `node -e "require('https').get('https://registry.npmjs.org/is-odd', r => process.exit(r.statusCode == 200 ? 0 : 1))"`,
		"node, plain":    `node -e "fetch('http://github.com').then(r => process.exit(r.status == 200 ? 0 : 1))"`,
		"go":             "mkdir g && cd g && go mod init x && go get golang.org/x/text@v0.20.0",
		"browser":        "timeout 30 " + browser + " --no-sandbox --dump-dom https://sum.golang.org/latest 2>/dev/null | grep -q 'go.sum database'",
		"cargo":          "cargo search --limit 1 serde",
	} {
		t.Run(name, func(t *testing.T) {
			if program := strings.Trim(strings.Fields(name)[0], ","); true {
				if program == "browser" {
					program = browser
				}
				if _, ok := a.run("command -v " + program); !ok {
					t.Skip(program, "isn't here")
				}
				if _, ok := a.run(name + " --version"); strings.Contains(name, " -m ") && !ok {
					t.Skip(name, "isn't here")
				}
			}
			if out, ok := a.run(command); !ok {
				t.Errorf("%s\n%v", out, refused())
			}
		})
	}
	if got := refused(); len(got) > 0 {
		t.Error("refused:", got)
	}
	for name, command := range map[string]string{
		"not on the list":           "curl -sSf -m 10 https://example.com",
		"for the agent only":        "curl -sSf -m 10 https://example.org",
		"an IP address":             "curl -sSfk -m 10 https://1.1.1.1",
		"an IP address, on its own": "curl -sSfk --noproxy '*' -m 5 https://1.1.1.1",
		"another port":              "curl -sSf -m 10 https://github.com:22",
		"DNS":                       `python3 -c "import socket; s=socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.sendto(b'x', ('1.1.1.1', 53))"`,
		"DNS over HTTPS":            "curl -sSf -m 10 'https://dns.google/resolve?name=example.com'",
		"to localhost":              "curl -sSf -m 10 http://localtest.me",
		"another name inside":       "curl -sSf -m 10 --connect-to example.com:443:github.com:443 https://example.com",
		"IPv6":                      "curl -sSf -6 --noproxy '*' -m 5 https://github.com",
	} {
		if out, ok := a.run(command); ok {
			t.Errorf("%s worked: %s", name, out)
		} else {
			t.Logf("%-26s %.150s", name, strings.ReplaceAll(out, "\n", " | "))
		}
	}
	t.Log(strings.Join(refused(), "\n"))
	for _, url := range []string{"https://example.org", "https://cloudready.dev"} {
		if got, ok := a.do("agent", "curl|-sSf|-m|20|-o|/dev/null|"+url); !ok {
			t.Error("the agent itself:", got)
		}
	}
}
