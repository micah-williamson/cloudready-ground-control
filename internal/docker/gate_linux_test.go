package docker

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gated gives a client of a gate, with a daemon behind it that says what arrives.
func gated(t *testing.T, in Inside) (g *gate, client *http.Client, at string) {
	t.Helper()
	behind := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" { // docker run -i
			c, both, _ := w.(http.Hijacker).Hijack()
			defer c.Close()
			io.WriteString(c, "HTTP/1.1 101 UPGRADED\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			line, _ := both.ReadString('\n')
			io.WriteString(c, "got "+line)
			return
		}
		fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.Path, r.Header.Get(header))
	}))
	t.Cleanup(behind.Close)
	g = newGate(in, func(context.Context) (net.Conn, error) { return net.Dial("tcp", behind.Listener.Addr().String()) })
	at = filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go g.serve(l)
	return g, &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return net.Dial("unix", at) }}}, at
}

func TestGate(t *testing.T) {
	const secret = "s3cret"
	send := func(c *http.Client, method, path, asked string) (int, string) {
		t.Helper()
		r, _ := http.NewRequest(method, "http://docker"+path, nil)
		if asked != "" {
			r.Header.Set(header, asked)
		}
		answer, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		text, _ := io.ReadAll(answer.Body)
		return answer.StatusCode, string(text)
	}
	for _, c := range []struct {
		push  Push
		asked string
		open  bool
	}{{Never, "", false}, {Never, secret, false}, {AskedFirst, "", false}, {AskedFirst, "another", false}, {AskedFirst, secret, true}, {Always, "", true}} {
		_, client, _ := gated(t, Inside{Push: c.push, Secret: Sum(secret)})
		for _, path := range []string{"/v1.52/images/r.example/x/push?tag=1", "/images/x/push", "/v1.52/images/x/push/", "//v1.52//images/x/push", "/v1.52/images/x%2Fy/push", "/v1.52/plugins/x/push", "/v1.52/images/x/%70ush", "/x/../images/x/push"} {
			code, text := send(client, "POST", path, c.asked)
			if (code == 200) != c.open || !c.open && !strings.Contains(text, "Outpost") && !strings.Contains(text, "push") {
				t.Errorf("%s with %q: %s gives %d %s", c.push, c.asked, path, code, text)
			}
			if strings.Contains(text, secret) {
				t.Error("the daemon gets the secret", text)
			}
		}
		if code, text := send(client, "POST", "/v1.52/images/create?fromImage=push", ""); code != 200 {
			t.Error("a pull:", code, text)
		}
	}
}

// A build that pushes opens it for as long as it runs.
func TestGateForABuild(t *testing.T) {
	g, client, at := gated(t, Inside{Push: AskedFirst, Secret: Sum("s3cret")})
	push := func() int {
		answer, err := client.Post("http://docker/images/x/push", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		answer.Body.Close()
		return answer.StatusCode
	}
	open := func(asked string) (net.Conn, int) {
		c, err := net.Dial("unix", at)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: docker\r\nContent-Length: 0\r\n%s: %s\r\n\r\n", mayPush, header, asked)
		answer, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		return c, answer.StatusCode
	}
	if c, code := open("another"); code != 403 || push() != 403 {
		t.Error(code)
	} else {
		c.Close()
	}
	c, code := open("s3cret")
	if code != 200 || push() != 200 {
		t.Error("a build that was asked about can't push", code)
	}
	c.Close()
	for end := time.Now().Add(5 * time.Second); g.count(0) > 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if push() != 403 {
		t.Error("it is still open after the build")
	}
}

func TestGateWithAStream(t *testing.T) {
	_, _, at := gated(t, Inside{Push: Never})
	c, err := net.Dial("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	io.WriteString(c, "POST /containers/x/attach HTTP/1.1\r\nHost: docker\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: 0\r\n\r\n")
	in := bufio.NewReader(c)
	answer, err := http.ReadResponse(in, nil)
	if err != nil || answer.StatusCode != 101 {
		t.Fatal(answer, err)
	}
	io.WriteString(c, "hello\n")
	if got, _ := in.ReadString('\n'); got != "got hello\n" {
		t.Error(got)
	}
}
