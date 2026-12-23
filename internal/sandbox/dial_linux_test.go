package sandbox

import (
	"errors"
	"fmt"
	"io"
	"net"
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
	a.works(`[ "$GROUND_CONTROL_PORTS" = ` + fmt.Sprintf("%d-%d ]", ports[0], ports[2]))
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
