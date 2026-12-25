package sandbox

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func dialed(t *testing.T, a *agent, port int) (string, error) {
	t.Helper()
	c, err := a.box.Dial(t.Context(), port)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(c, "GET /code HTTP/1.0\r\n\r\n")
	data, err := io.ReadAll(c)
	return string(data), err
}

// onlyByDial checks that the servers of an agent aren't open on this computer, and that only Dial reaches them. `other` is a port of another agent.
func onlyByDial(t *testing.T, a *agent, other int) {
	t.Helper()
	ports := a.box.Ports()
	if len(ports) != 3 {
		t.Fatal("ports:", ports)
	}
	a.works(`[ "$OUTPOST_PORTS" = ` + fmt.Sprintf("%d-%d ]", ports[0], ports[2]))
	if _, err := dialed(t, a, ports[1]); err == nil {
		t.Error("nothing answers there")
	}
	// A command can't put itself between
	a.fails("rm -f " + doorWay)
	a.fails("mv " + doorWay + " /tmp/door")
	a.fails(fmt.Sprintf(`python3 -c "import socket; socket.socket(socket.AF_UNIX).connect('%s')"`, doorWay))
	a.fails("kill -9 1; kill -0 1 && false")
	for i, address := range []string{"127.0.0.1", "::1"} {
		a.works(fmt.Sprintf("python3 -m http.server --bind %s %d >/dev/null 2>&1 &", address, ports[i]))
		a.works(fmt.Sprintf("for i in $(seq 50); do curl -sS -m 3 http://localhost:%d/code && break; sleep .1; done", ports[i]))
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", ports[i]), time.Second); err == nil {
			c.Close()
			t.Error("the port is open on this computer")
		}
		for range 3 {
			if got, err := dialed(t, a, ports[i]); err != nil || len(got) < 20 {
				t.Errorf("%s: %q %v", address, got, err)
			}
		}
	}
	a.works("python3 -m http.server 8301 >/dev/null 2>&1 & sleep 1")
	for _, port := range []int{8301, other, 22, 0, -1, 65536 + ports[0]} {
		if _, err := dialed(t, a, port); !errors.Is(err, ErrNotItsPort) {
			t.Errorf("%d: %v", port, err)
		}
	}
}

func TestAPortThatSomeoneTook(t *testing.T) {
	_, c := computer(t)
	made, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	taken := made.Ports()
	if data, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range"); err == nil {
		var from, to int
		if fmt.Sscan(string(data), &from, &to); from >= 32768 && taken[len(taken)-1] >= from {
			t.Errorf("%v are for outgoing connections, which begin at %d", taken, from)
		}
	}
	address := fmt.Sprintf("127.0.0.1:%d", taken[1])
	if l, err := net.Listen("tcp4", address); err == nil {
		l.Close()
		t.Error("another program can have the port before the agent starts")
	}
	made.(*box).letGo()
	l, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	if err := made.Start(made.Agent("true")); !errors.Is(err, ErrPortTaken) {
		t.Error(err)
	}
	if err := made.Close(); err != nil {
		t.Error(err)
	}
	l.Close()
	if next := start(t, c).box.Ports(); next[0] == taken[0] {
		t.Error("the same ports again:", next)
	}
}
