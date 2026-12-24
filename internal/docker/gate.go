//go:build linux

package docker

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// gate passes on what clients want from the daemon. The daemon itself can't be reached by commands, so also a client under another name has to have been
// asked about before it pushes. It isn't what keeps an agent from publishing something: a command can speak to a registry without any Docker. That is
// up to the logins, which are closed, and to the filter for websites.
type gate struct {
	in   Inside
	next *httputil.ReverseProxy

	mu      sync.RWMutex // held for reading while something is asked, and for writing while the images are saved
	state   sync.Mutex
	changed time.Time // when something about the images last did
	used    time.Time
}

type peer struct{}

func newGate(in Inside, dial func(context.Context) (net.Conn, error)) *gate {
	g := &gate{in: in, used: time.Now()}
	g.next = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = "http", "docker", r.In.Host
		},
		Transport:     &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }, DisableCompression: true},
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			say(w, http.StatusBadGateway, "Docker of Outpost doesn't answer: "+err.Error())
		},
	}
	return g
}

func (g *gate) serve(l net.Listener) error {
	s := http.Server{Handler: g, ErrorLog: log.New(io.Discard, "", 0), ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		return context.WithValue(ctx, peer{}, asked(c))
	}}
	return s.Serve(l)
}

var (
	pushing  = regexp.MustCompile(`^(/v[0-9.]+)?/+(images/.+/push|plugins/.+/push)/*$`)
	building = regexp.MustCompile(`^(/v[0-9.]+)?/+(build|session|grpc|commit|images)(/|$)`)
)

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if pushing.MatchString(r.URL.Path) {
		if value, _ := r.Context().Value(peer{}).(string); !g.in.may(value) {
			say(w, http.StatusForbidden, g.in.pushes(value).Error())
			return
		}
	}
	g.next.ServeHTTP(w, r)
	g.state.Lock()
	defer g.state.Unlock()
	g.used = time.Now()
	if r.Method != http.MethodGet && r.Method != http.MethodHead && building.MatchString(r.URL.Path) {
		g.changed = g.used
	}
}

func say(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	fmt.Fprintf(w, "{\"message\":%q}\n", text)
}

func (in Inside) may(asked string) bool {
	return in.Push == Always || in.Push == AskedFirst && subtle.ConstantTimeCompare([]byte(Sum(asked)), []byte(in.Secret)) == 1
}

// Sum is what Inside.Secret has of the secret in Asked.
func Sum(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// asked is that variable of the process at the other end.
func asked(c net.Conn) (value string) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return ""
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return ""
	}
	raw.Control(func(fd uintptr) {
		if who, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED); err == nil {
			data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", who.Pid))
			for e := range strings.SplitSeq(string(data), "\x00") {
				if v, ok := strings.CutPrefix(e, Asked+"="); ok {
					value = v
				}
			}
		}
	})
	return value
}
