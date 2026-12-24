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
	"path"
	"regexp"
	"sync"
	"time"
)

// gate passes on what clients want from the daemon. Commands can't reach the daemon itself, so also a client under another name has to have been asked
// about before it pushes. It isn't what keeps an agent from publishing something: a command can speak to a registry without any Docker, and a container
// with all rights can reach the daemon. That is up to the logins, which are closed, and to the filter for websites.
type gate struct {
	in   Inside
	next *httputil.ReverseProxy

	mu      sync.RWMutex // held for reading while something is asked, and for writing while the images are saved
	state   sync.Mutex
	builds  int       // that may push, and run now
	wait    int       // how many wait for mu
	changed time.Time // when something about the images last did
	used    time.Time
}

const (
	// header has what is in Asked. The command `docker` adds it.
	header = "Outpost-Asked"
	// mayPush is asked for, with the header, for as long as a build runs that pushes: the program for builds adds no header by itself.
	mayPush = "/outpost/may-push"
)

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
	s := http.Server{Handler: g, ErrorLog: log.New(io.Discard, "", 0)}
	return s.Serve(l)
}

var (
	pushing  = regexp.MustCompile(`^(/v[0-9.]+)?/(images|plugins)/.+/push$`)
	building = regexp.MustCompile(`^(/v[0-9.]+)?/(build|session|grpc|commit|images)(/|$)`)
)

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.waiting(1)
	g.mu.RLock()
	defer g.mu.RUnlock()
	g.waiting(-1)
	to := path.Clean(r.URL.Path) // as the daemon reads it
	if to == mayPush {
		if !g.in.may(r.Header.Get(header)) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		g.count(1)
		defer g.count(-1)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}
	if pushing.MatchString(to) && g.count(0) == 0 {
		if err := g.in.pushes(r.Header.Get(header)); err != nil {
			say(w, http.StatusForbidden, err.Error())
			return
		}
	}
	r.Header.Del(header)
	g.next.ServeHTTP(w, r)
	g.state.Lock()
	defer g.state.Unlock()
	g.used = time.Now()
	if r.Method != http.MethodGet && r.Method != http.MethodHead && building.MatchString(to) {
		g.changed = g.used
	}
}

func (g *gate) count(more int) int {
	g.state.Lock()
	defer g.state.Unlock()
	g.builds += more
	return g.builds
}

func (g *gate) waiting(more int) int {
	g.state.Lock()
	defer g.state.Unlock()
	g.wait += more
	return g.wait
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
