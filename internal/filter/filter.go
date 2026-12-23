// Package filter is the only way out for something in a sandbox that may only reach some websites. README.md says what it holds and what it doesn't.
//
// It is a proxy for HTTP and HTTPS. It doesn't open what is encrypted: it checks the name that a program asks for, that the connection is really for
// that name, and that the name doesn't lead to this computer or the local network.
//
//	commands, own := filter.ForAgent(store.Allows(), filter.ClaudeCode, server, refused)
//	sandbox.Config{Internet: sandbox.Listed, Way: commands, Own: own, …}
package filter

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Config says what is open. The zero value opens nothing.
type Config struct {
	// Allowed is asked for each connection, with a name as Name gives it. So a change counts at once.
	Allowed func(name string) bool
	// Ask is for a name that isn't allowed, once, and can take as long as a person does. The answer counts for as long as the filter is there.
	// Without it, there is no question.
	Ask func(ctx context.Context, name string) bool
	// Exact are addresses such as "127.0.0.1:4000" that are open without any check. Only for what the person set, such as a CloudReady of their own.
	Exact []string
	// Refused hears of each website that was refused, once. It must not block.
	Refused func(Refusal)
	// Say is what the program that asked gets to read, in place of Refusal.ForAgent.
	Say func(Refusal) string
}

// Why something was refused.
type Why string

const (
	NotListed Why = "not listed"
	NoName    Why = "no name"   // An IP address, or something that isn't a name at all
	Port      Why = "port"      // Not one of a website
	Local     Why = "local"     // The name leads to this computer or the local network
	Different Why = "different" // The connection was for another website than it said
	Many      Why = "many"      // The last that is told: a program is trying one after the other
	longest       = 100         // characters of something that isn't a name
	most          = 50          // websites that are told
	mostAsked     = 3           // questions at the same time
	patience      = time.Minute // for the start of a connection
	limit         = 1000        // connections at the same time
)

// Refusal is what was refused. It is safe to show: what isn't a name is in quotes, and cut.
type Refusal struct {
	Name string
	Why  Why
}

// String is for the log, and for the person.
func (r Refusal) String() string {
	switch r.Why {
	case NotListed:
		return r.Name + " isn't on the list of websites"
	case NoName:
		return r.Name + " isn't the name of a website, and only those are open"
	case Port:
		return r.Name + " was asked for on a port that isn't one of a website. Only 443 and 80 are open"
	case Local:
		return r.Name + " leads to this computer or the local network, which is closed"
	case Different:
		return "a connection to " + r.Name + " was really for something else, or not encrypted as it should be"
	}
	return "more websites were refused, and won't be named"
}

// ForAgent is what the agent hears, and the program that asked.
func (r Refusal) ForAgent() string {
	text := "Ground Control refused a connection: " + r.String() + "."
	if r.Why == NotListed {
		text += " Only the person can add it, on their computer: ground-control websites --add " + r.Name
	}
	return text
}

// Filter is one way out. Make another one for whatever has a list of its own.
type Filter struct {
	config    Config
	told      *told
	plain     *httputil.ReverseProxy
	dialer    net.Dialer
	open      func(netip.Addr) bool // outside, unless a test sets it
	connectTo func(ctx context.Context, address string) (net.Conn, error)
	places    chan struct{}
	ctx       context.Context
	end       context.CancelFunc

	mu     sync.Mutex
	asked  map[string]*question
	asking int
}

type question struct {
	done chan struct{}
	yes  bool
}

// told is what was refused already.
type told struct {
	mu   sync.Mutex
	seen map[Refusal]bool
}

func New(c Config) *Filter {
	f := &Filter{config: c, told: &told{seen: map[Refusal]bool{}}, open: outside, places: make(chan struct{}, limit), asked: map[string]*question{}}
	f.ctx, f.end = context.WithCancel(context.Background())
	// The address is checked in the moment of connecting, so nothing can change it between the check and the connection
	f.dialer = net.Dialer{Timeout: 20 * time.Second, ControlContext: func(ctx context.Context, _, address string, _ syscall.RawConn) error {
		at, err := netip.ParseAddrPort(address)
		if err != nil || ctx.Value(exact{}) == nil && !f.open(at.Addr()) {
			return errLocal
		}
		return nil
	}}
	f.connectTo = func(ctx context.Context, address string) (net.Conn, error) {
		return f.dialer.DialContext(ctx, "tcp", address)
	}
	quiet := log.New(io.Discard, "", 0)
	f.plain = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = "http", r.In.URL.Host, strings.TrimSuffix(r.In.URL.Host, ":80")
		},
		Transport:     &http.Transport{DialContext: f.dial, DisableCompression: true, MaxIdleConns: 20, IdleConnTimeout: patience},
		ErrorHandler:  func(w http.ResponseWriter, r *http.Request, err error) { f.failed(w, r.URL.Hostname(), err) },
		FlushInterval: -1, ErrorLog: quiet,
	}
	return f
}

// ForAgent makes the two that an agent needs: one for its commands, with only the list, and one for the agent itself, which also has to reach its
// model, its login and CloudReady at server. What both refuse is told once.
func ForAgent(allowed func(string) bool, needs []string, server string, refused func(Refusal)) (commands, own *Filter) {
	c := Config{Allowed: allowed, Refused: refused}
	commands = New(c)
	needs = slices.Clone(needs)
	if u, err := url.Parse(server); err == nil {
		name, ok := Name(u.Hostname())
		if port := u.Port(); ok && u.Scheme == "https" && (port == "" || port == "443") {
			needs = append(needs, name)
		} else if u.Host != "" {
			if port == "" {
				port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
			}
			c.Exact = []string{net.JoinHostPort(strings.ToLower(u.Hostname()), port)}
		}
	}
	c.Allowed = func(name string) bool { return On(needs, name) || allowed(name) }
	own = New(c)
	own.told = commands.told
	return commands, own
}

// Serve answers on a listener until that is closed. Then all of its connections end.
func (f *Filter) Serve(l net.Listener) error {
	defer f.Close()
	server := f.server(f)
	defer server.Close()
	return server.Serve(l)
}

// Close ends all connections and questions. The filter can't be used again.
func (f *Filter) Close() { f.end() }

func (f *Filter) server(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: patience, IdleTimeout: 5 * patience, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return f.ctx }}
}

func (f *Filter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case f.places <- struct{}{}:
		defer func() { <-f.places }()
	default:
		http.Error(w, "Ground Control: too many connections at once", http.StatusServiceUnavailable)
		return
	}
	switch {
	case r.Method == http.MethodConnect:
		f.connect(w, r)
	case r.URL.Scheme == "http" && r.URL.Host != "" && r.URL.User == nil:
		port := r.URL.Port()
		if port == "" {
			port = "80"
		}
		if address, ok := f.admit(w, r, r.URL.Hostname(), port); ok {
			f.forward(w, r, address)
		}
	default: // Also how the sandbox checks that the filter is there
		http.Error(w, "This is the filter of Ground Control. It is a proxy for websites", http.StatusBadRequest)
	}
}

// admit decides about a name and a port, and says no by itself.
func (f *Filter) admit(w http.ResponseWriter, r *http.Request, host, port string) (address string, ok bool) {
	address = net.JoinHostPort(strings.ToLower(host), port)
	if slices.Contains(f.config.Exact, address) {
		return address, true
	}
	name, ok := Name(host)
	switch {
	case !ok:
		f.refuse(w, Refusal{fmt.Sprintf("%.*q", longest, host), NoName})
	case port != "443" && port != "80":
		f.refuse(w, Refusal{name, Port})
	case f.config.Allowed != nil && f.config.Allowed(name), f.ask(r.Context(), name):
		return net.JoinHostPort(name, port), true
	default:
		f.refuse(w, Refusal{name, NotListed})
	}
	return "", false
}

// ask puts a question once for each name, however many connections wait for it.
func (f *Filter) ask(ctx context.Context, name string) bool {
	if f.config.Ask == nil {
		return false
	}
	f.mu.Lock()
	q := f.asked[name]
	if q == nil {
		if f.asking >= mostAsked {
			f.mu.Unlock()
			return false
		}
		f.asking++
		q = &question{done: make(chan struct{})}
		f.asked[name] = q
		go func() {
			q.yes = f.config.Ask(f.ctx, name)
			f.mu.Lock()
			f.asking--
			f.mu.Unlock()
			close(q.done)
		}()
	}
	f.mu.Unlock()
	select {
	case <-q.done:
		return q.yes
	case <-ctx.Done():
		return false
	}
}

func (f *Filter) refuse(w http.ResponseWriter, r Refusal) {
	if w != nil {
		text := r.ForAgent()
		if f.config.Say != nil {
			text = f.config.Say(r)
		}
		http.Error(w, text, http.StatusForbidden)
	}
	f.told.mu.Lock()
	n := len(f.told.seen)
	tell := n <= most && !f.told.seen[r]
	if tell {
		if n == most {
			r = Refusal{Why: Many}
		}
		f.told.seen[r] = true
	}
	f.told.mu.Unlock()
	if tell && f.config.Refused != nil {
		f.config.Refused(r)
	}
}

func (f *Filter) failed(w http.ResponseWriter, host string, err error) {
	if errors.Is(err, errLocal) {
		f.refuse(w, Refusal{host, Local})
		return
	}
	http.Error(w, fmt.Sprintf("Ground Control couldn't connect to %s: %v", host, err), http.StatusBadGateway)
}

type exact struct{}

// dial only gets addresses that admit gave.
func (f *Filter) dial(ctx context.Context, _, address string) (net.Conn, error) {
	if slices.Contains(f.config.Exact, address) {
		ctx = context.WithValue(ctx, exact{}, true)
	}
	return f.connectTo(ctx, address)
}

// forward passes on one request without encryption. It never follows a redirect: the program asks again, for the new name.
func (f *Filter) forward(w http.ResponseWriter, r *http.Request, address string) {
	r.URL.Host = address
	f.plain.ServeHTTP(w, r)
}

// connect is for HTTPS, and for programs that use it for all they do.
func (f *Filter) connect(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		f.refuse(w, Refusal{fmt.Sprintf("%.*q", longest, r.Host), NoName})
		return
	}
	address, ok := f.admit(w, r, host, port)
	if !ok {
		return
	}
	name, _, _ := net.SplitHostPort(address)
	open := slices.Contains(f.config.Exact, address)
	var there net.Conn
	if port != "80" || open {
		if there, err = f.dial(r.Context(), "tcp", address); err != nil {
			f.failed(w, name, err)
			return
		}
		defer there.Close()
	}
	here, buffer, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer here.Close()
	defer context.AfterFunc(f.ctx, func() {
		here.Close()
		if there != nil {
			there.Close()
		}
	})()
	here.SetDeadline(time.Time{})
	if _, err := io.WriteString(here, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	from := &replay{Conn: here, from: buffer.Reader}
	switch {
	case open:
	case port == "80":
		f.unencrypted(from, address)
		return
	default:
		here.SetReadDeadline(time.Now().Add(patience))
		start, asked := hello(from)
		if from.ended && asked == "" { // It gave up before it said anything, as programs do with a connection that they don't need after all
			return
		}
		if asked != name {
			f.refuse(nil, Refusal{name, Different})
			return
		}
		here.SetReadDeadline(time.Time{})
		if _, err := there.Write(start); err != nil {
			return
		}
	}
	both(from, there)
}

// unencrypted reads the requests in a tunnel to port 80, so that they are all for the website that was checked.
func (f *Filter) unencrypted(c net.Conn, address string) {
	name, _, _ := net.SplitHostPort(address)
	ended := make(chan struct{})
	var working sync.WaitGroup // Also after an upgrade, such as to a WebSocket
	server := f.server(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		working.Add(1)
		defer working.Done()
		if asked, _ := Name(strings.TrimSuffix(r.Host, ":80")); asked != name || r.Method == http.MethodConnect || r.URL.IsAbs() && r.URL.Scheme != "http" {
			f.refuse(w, Refusal{name, Different})
			return
		}
		f.forward(w, r, address)
	}))
	server.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed || s == http.StateHijacked {
			close(ended)
		}
	}
	server.Serve(&single{conn: c})
	<-ended
	working.Wait()
}

// single is a listener for a connection that is there already.
type single struct{ conn net.Conn }

func (s *single) Accept() (net.Conn, error) {
	if c := s.conn; c != nil {
		s.conn = nil
		return c, nil
	}
	return nil, net.ErrClosed
}
func (s *single) Close() error   { return nil }
func (s *single) Addr() net.Addr { return &net.UnixAddr{} }

// replay reads what was read ahead first.
type replay struct {
	net.Conn
	from  io.Reader
	ended bool
}

func (r *replay) Read(p []byte) (int, error) {
	n, err := r.from.Read(p)
	r.ended = err != nil
	return n, err
}
func (r *replay) CloseWrite() error { return closeWrite(r.Conn) }

func closeWrite(c net.Conn) error {
	if c, ok := c.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return c.Close()
}

// both copies in both directions until both have ended.
func both(a, b net.Conn) {
	var wait sync.WaitGroup
	for _, way := range [][2]net.Conn{{a, b}, {b, a}} {
		wait.Go(func() {
			if _, err := io.Copy(way[0], way[1]); err != nil {
				a.Close()
				b.Close()
			}
			closeWrite(way[0])
		})
	}
	wait.Wait()
}

// hello reads the first message of TLS, and gives the name that is in it. It is "" when that isn't TLS or has no name.
func hello(c net.Conn) (read []byte, name string) {
	l := &listening{Conn: c}
	tls.Server(l, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		name, _ = Name(h.ServerName)
		return nil, errors.New("only the name is needed")
	}}).Handshake()
	return l.read, name
}

// listening keeps what is read, and sends nothing.
type listening struct {
	net.Conn
	read []byte
}

func (l *listening) Read(p []byte) (int, error) {
	n, err := l.Conn.Read(p)
	l.read = append(l.read, p[:n]...)
	return n, err
}
func (l *listening) Write(p []byte) (int, error) { return len(p), nil }
