package browser

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/filter"
	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
	"github.com/micah-williamson/cloudready-ground-control/internal/settings"
)

// mostNo is how many websites the person refuses before a window can't ask about others any more.
const mostNo = 5

// gate is the only way out of the window. It is a proxy that runs in Ground Control, outside of the sandbox, and decides about each connection: those to
// this computer here, and those to websites in a filter.
type gate struct {
	config Config
	server Server
	filter *filter.Filter
	plain  *httputil.ReverseProxy
	http   *http.Server
	ctx    context.Context
	end    context.CancelFunc

	mu      sync.Mutex
	no      int
	refused map[string]bool // what the log has already
}

func newGate(c Config, s Server) *gate {
	g := &gate{config: c, server: s, refused: map[string]bool{}}
	g.ctx, g.end = context.WithCancel(context.Background())
	f := filter.Config{Say: say, Refused: func(r filter.Refusal) {
		if !filter.On(itself, r.Name) {
			g.note(refusal(r))
		}
	}}
	switch c.Internet {
	case protocol.Allow:
		f.Allowed = func(string) bool { return true }
	case protocol.Ask:
		f.Ask = g.ask
	}
	g.filter = filter.New(f)
	quiet := log.New(io.Discard, "", 0)
	g.plain = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = "http", r.In.URL.Host, r.In.URL.Host
			r.Out.URL.RawQuery = r.In.URL.RawQuery // as it is, also when it isn't well-formed
		},
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			number, err := strconv.Atoi(port)
			if err != nil {
				return nil, err
			}
			return g.dial(ctx, number)
		}, DisableCompression: true, MaxIdleConns: 20, IdleConnTimeout: time.Minute},
		ErrorHandler:  func(w http.ResponseWriter, r *http.Request, _ error) { nobody(w, r.URL.Port()) },
		FlushInterval: -1, ErrorLog: quiet,
	}
	g.http = &http.Server{Handler: g, ReadHeaderTimeout: time.Minute, IdleTimeout: 5 * time.Minute, ErrorLog: quiet,
		BaseContext: func(net.Listener) context.Context { return g.ctx }}
	return g
}

// close ends all connections, and takes open questions back.
func (g *gate) close() {
	g.end()
	g.filter.Close()
	g.http.Close()
}

func say(r filter.Refusal) string {
	return "Ground Control doesn't let this window open " + r.Name + ". \"Browser, public internet\" in its menu says which websites a window can open."
}

// refusal is for the log. The texts of the filter are about the list of an agent, which doesn't count for a window.
func refusal(r filter.Refusal) string {
	if r.Why == filter.NotListed {
		return r.Name
	}
	return r.String()
}

func (g *gate) note(text string) {
	g.mu.Lock()
	told := g.refused[text] || len(g.refused) > 50
	g.refused[text] = true
	g.mu.Unlock()
	if !told {
		g.config.Log("Refused for the window: %s", text)
	}
}

// itself are websites that the browsers open on their own. Nobody is asked about those.
var itself = []string{"clients2.google.com", "update.googleapis.com", "edge.microsoft.com", "config.edge.skype.com", "*.brave.com"}

func (g *gate) ask(ctx context.Context, website string) bool {
	if filter.On(itself, website) {
		return false
	}
	g.mu.Lock()
	enough := g.no >= mostNo
	g.mu.Unlock()
	if enough {
		return false
	}
	yes, err := g.config.Ask(ctx, website)
	if err != nil {
		return false
	}
	if !yes {
		g.mu.Lock()
		g.no++
		g.mu.Unlock()
	}
	return yes
}

// here says whether a name is this computer, as a browser takes it.
func here(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "127.0.0.1" || host == "::1"
}

// open says whether the window may reach a port of localhost.
func (g *gate) open(port int) bool {
	switch g.config.Localhost {
	case settings.AllPorts:
		return port > 0 && port < 1<<16
	case settings.OwnPorts:
		return slices.Contains(g.server.Ports(), port)
	}
	return false
}

func (g *gate) dial(ctx context.Context, port int) (net.Conn, error) {
	if !g.open(port) {
		return nil, sandbox.ErrNotItsPort
	}
	if slices.Contains(g.server.Ports(), port) {
		return g.server.Dial(ctx, port)
	}
	return sandbox.Localhost(ctx, port)
}

func nobody(w http.ResponseWriter, port string) {
	http.Error(w, "Nothing answers on port "+port+". The server of the agent may have ended.", http.StatusBadGateway)
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, port := r.URL.Hostname(), r.URL.Port()
	if r.Method == http.MethodConnect {
		var err error
		if host, port, err = net.SplitHostPort(r.Host); err != nil {
			http.Error(w, "This isn't an address", http.StatusBadRequest)
			return
		}
	}
	if !here(host) {
		g.filter.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodConnect && r.URL.Scheme != "http" {
		http.Error(w, "Only for http", http.StatusBadRequest)
		return
	}
	if port == "" {
		port = "80"
	}
	number, err := strconv.Atoi(port)
	if err != nil || !g.open(number) {
		g.note(fmt.Sprintf("port %.10q of this computer, which isn't one of the agent", port))
		http.Error(w, "Ground Control doesn't let this window open port "+port+" of this computer, because it isn't one of the agent.", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodConnect {
		g.plain.ServeHTTP(w, r)
		return
	}
	there, err := g.dial(r.Context(), number)
	if err != nil {
		nobody(w, port)
		return
	}
	defer there.Close()
	conn, buffer, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	defer context.AfterFunc(g.ctx, func() { conn.Close(); there.Close() })()
	conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	join(conn, buffer, there)
}

// join copies in both directions until both have ended. `from` reads what comes from a.
func join(a net.Conn, from io.Reader, b net.Conn) {
	one := func(to net.Conn, from io.Reader) {
		if _, err := io.Copy(to, from); err != nil {
			a.Close()
			b.Close()
		} else if half, ok := to.(interface{ CloseWrite() error }); ok {
			half.CloseWrite()
		} else {
			to.Close()
		}
	}
	var both sync.WaitGroup
	both.Go(func() { one(b, from) })
	one(a, b)
	both.Wait()
}
