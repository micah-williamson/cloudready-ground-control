package filter

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNames(t *testing.T) {
	for text, want := range map[string]string{
		"Example.COM.": "example.com", "a-b.example.com": "a-b.example.com", "xn--bcher-kva.example": "xn--bcher-kva.example", "_x.example.com": "_x.example.com",
		"127.0.0.1": "", "127.1": "", "2130706433": "", "0x7f000001": "", "0x7f.0.0.0x1": "", "1.2.3.0x4": "", "::1": "", "[::1]": "", "localhost": "", "": "", ".": "", "..": "",
		"a..b": "", "-a.example.com": "", "exa mple.com": "", "example.com\n.org": "", "bücher.example": "", "example.com%00.org": "", strings.Repeat("a", 64) + ".com": "",
		strings.Repeat("a.", 130) + "com": "",
	} {
		if got, ok := Name(text); got != want || ok != (want != "") {
			t.Errorf("Name(%q) = %q %v", text, got, ok)
		}
	}
	for text, want := range map[string]string{
		"example.com": "example.com", " https://Example.com/a?b ": "example.com", "https://example.com:443": "example.com", "*.example.com": "*.example.com", "example.com/path": "example.com",
		"https://example.com:8443": "", "example.com:22": "", "1.1.1.1": "", "https://[::1]/": "", "*": "", "*.": "", "*.com": "", "a.*.com": "", "localhost": "", "ftp://example.com": "",
		"bücher.example": "", "": "", "https://github.com@evil.example/": "",
	} {
		got, err := Entry(text)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Entry(%q) = %q %v", text, got, err)
		}
	}
	for _, e := range Start {
		if got, err := Entry(e); got != e || err != nil {
			t.Error(e, got, err)
		}
	}
	list := []string{"example.com", "*.example.org"}
	for name, want := range map[string]bool{"example.com": true, "www.example.com": false, "a.example.org": true, "a.b.example.org": true, "example.org": false, "evilexample.org": false,
		"evilexample.com": false, "example.com.evil.net": false} {
		if On(list, name) != want {
			t.Error(name, !want)
		}
	}
}

func TestAddresses(t *testing.T) {
	for address, want := range map[string]bool{
		"1.1.1.1": true, "140.82.121.3": true, "2606:4700:4700::1111": true, "64:ff9b::101:101": true, "::ffff:1.1.1.1": true,
		"127.0.0.1": false, "127.8.8.8": false, "0.0.0.0": false, "10.1.2.3": false, "172.20.0.1": false, "192.168.1.1": false, "169.254.169.254": false, "100.100.1.1": false,
		"224.0.0.1": false, "255.255.255.255": false, "198.18.0.1": false, "::1": false, "::": false, "fe80::1": false, "fd00::1": false, "ff02::1": false, "::ffff:127.0.0.1": false,
		"::ffff:192.168.1.1": false, "::127.0.0.1": false, "64:ff9b::7f00:1": false, "64:ff9b::a00:1": false, "2002:7f00:1::": false, "2001:0:1::": false, "168.63.129.16": false,
	} {
		if outside(netip.MustParseAddr(address)) != want {
			t.Error(address, !want)
		}
	}
	own, _ := net.InterfaceAddrs()
	for _, a := range own {
		if ip, _ := netip.AddrFromSlice(a.(*net.IPNet).IP); outside(ip) {
			t.Error("this computer is outside:", ip)
		}
	}
}

// names is a DNS server that gives what the test says, and counts.
type names struct {
	address string
	answer  func(name string) netip.Addr
	mu      sync.Mutex
	asked   []string
}

func dns(t *testing.T, answer func(string) netip.Addr) *names {
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	n := &names{address: c.LocalAddr().String(), answer: answer}
	go func() {
		data := make([]byte, 1500)
		for {
			_, from, err := c.ReadFrom(data)
			if err != nil {
				return
			}
			end, parts := 12, []string{}
			for data[end] != 0 {
				parts = append(parts, string(data[end+1:end+1+int(data[end])]))
				end += 1 + int(data[end])
			}
			end += 5
			name, kind := strings.Join(parts, "."), binary.BigEndian.Uint16(data[end-4:])
			n.mu.Lock()
			n.asked = append(n.asked, name)
			n.mu.Unlock()
			out := append(slices.Clone(data[:2]), 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0)
			out = append(out, data[12:end]...)
			if ip := n.answer(name); ip.Is4() && kind == 1 || ip.Is6() && kind == 28 {
				out[7] = 1
				raw := ip.AsSlice()
				out = append(out, 0xc0, 12, 0, byte(kind), 0, 1, 0, 0, 0, 0, 0, byte(len(raw)))
				out = append(out, raw...)
			}
			c.WriteTo(out, from)
		}
	}()
	return n
}

func (n *names) list() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.asked)
}

func (n *names) resolver() *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "udp4", n.address)
	}}
}

// setting is a filter with websites that are on this computer in truth.
type setting struct {
	t       *testing.T
	filter  *Filter
	proxy   string
	names   *names
	mu      sync.Mutex
	refused []Refusal
}

func set(t *testing.T, c Config) *setting {
	s := &setting{t: t}
	told := c.Refused
	c.Refused = func(r Refusal) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.refused = append(s.refused, r)
		if told != nil {
			told(r)
		}
	}
	if c.Allowed == nil {
		c.Allowed = func(name string) bool { return On([]string{"good.example", "*.wild.example"}, name) }
	}
	s.names = dns(t, func(string) netip.Addr { return netip.MustParseAddr("127.0.0.1") })
	s.filter = New(c)
	s.filter.dialer.Resolver = s.names.resolver()
	s.filter.open = func(ip netip.Addr) bool { return ip.IsLoopback() }
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.proxy = l.Addr().String()
	go s.filter.Serve(l)
	t.Cleanup(func() { l.Close() })
	return s
}

// at sends connections for a port of a website to a server of the test. The name and the address are checked as always.
func (s *setting) at(port string, server net.Addr) {
	real := s.filter.connectTo
	s.filter.connectTo = func(ctx context.Context, address string) (net.Conn, error) {
		if host, p, _ := net.SplitHostPort(address); p == port {
			address = net.JoinHostPort(host, fmt.Sprint(server.(*net.TCPAddr).Port))
		}
		return real(ctx, address)
	}
}

func (s *setting) talk(text string) string {
	s.t.Helper()
	c, err := net.Dial("tcp", s.proxy)
	if err != nil {
		s.t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(c, text)
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		return err.Error()
	}
	body := make([]byte, 400)
	n, _ := io.ReadFull(res.Body, body)
	return res.Status + " " + string(body[:n])
}

func (s *setting) client(from *http.Client) *http.Client {
	c := *from
	transport := &http.Transport{}
	if old, ok := from.Transport.(*http.Transport); ok {
		transport = old.Clone()
	}
	transport.DialContext = nil
	transport.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: s.proxy})
	c.Transport, c.Timeout = transport, 5*time.Second
	return &c
}

func read(c *http.Client, url string) string {
	res, err := c.Get(url)
	if err != nil {
		return "error: " + err.Error()
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.Status + " " + string(data)
}

// The certificate of httptest is for example.com and what is below it.
func certified(name string) bool { return On([]string{"example.com", "good.example"}, name) }

func handshake(c net.Conn, config *tls.Config) { tls.Client(c, config).Handshake() }

func TestWebsites(t *testing.T) {
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "http://evil.example/", http.StatusFound)
			return
		}
		fmt.Fprint(w, "page of ", r.Host, " ", r.Header.Get("Proxy-Authorization"))
	})
	plain, secure := httptest.NewServer(page), httptest.NewTLSServer(page)
	defer plain.Close()
	defer secure.Close()
	s := set(t, Config{Allowed: certified})
	s.at("80", plain.Listener.Addr())
	s.at("443", secure.Listener.Addr())
	c := s.client(secure.Client())

	if got := read(c, "https://example.com/"); got != "200 OK page of example.com " {
		t.Error(got)
	}
	if got := read(c, "http://good.example/"); got != "200 OK page of good.example " {
		t.Error(got)
	}
	// As Node does it: a tunnel, also without encryption
	c80, err := net.Dial("tcp", s.proxy)
	if err != nil {
		t.Fatal(err)
	}
	defer c80.Close()
	c80.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(c80)
	fmt.Fprint(c80, "CONNECT good.example:80 HTTP/1.1\r\nHost: good.example:80\r\n\r\n")
	if res, err := http.ReadResponse(r, &http.Request{Method: "CONNECT"}); err != nil || res.StatusCode != 200 {
		t.Fatal(res, err)
	}
	for _, try := range [][2]string{{"good.example", "200 OK"}, {"evil.example", "403 Forbidden"}} {
		fmt.Fprintf(c80, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", try[0])
		res, err := http.ReadResponse(r, nil)
		if err != nil || res.Status != try[1] {
			t.Fatal(try, res, err)
		}
		io.Copy(io.Discard, res.Body)
	}
	// The answer is passed on, and the new name is another question
	if got := read(c, "http://good.example/away"); !strings.HasPrefix(got, "403") || !strings.Contains(got, "ground-control websites --add evil.example") {
		t.Error(got)
	}
	if got := s.talk("GET / HTTP/1.1\r\nHost: good.example\r\n\r\n"); !strings.HasPrefix(got, "400") {
		t.Error("not a proxy request:", got)
	}
}

func TestRefused(t *testing.T) {
	var arrived atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { arrived.Add(1) }))
	defer evil.Close()
	_, port, _ := net.SplitHostPort(evil.Listener.Addr().String())
	s := set(t, Config{})
	s.at("80", evil.Listener.Addr())
	for _, target := range []string{"evil.example:443", "evil.example:80", "127.0.0.1:" + port, "127.0.0.1:443", "[::1]:443", "[::ffff:127.0.0.1]:80", "2130706433:80", "127.1:80", "localhost:" + port,
		"good.example:" + port, "good.example:22", "good.example.evil.example:443", "good.example@evil.example:443", "evil.example#good.example:443", "good.example\x00.evil.example:443", "wild.example:443"} {
		if got := s.talk("CONNECT " + target + " HTTP/1.1\r\nHost: good.example\r\n\r\n"); !strings.HasPrefix(got, "403") && !strings.HasPrefix(got, "400") {
			t.Error(target, "gave", got)
		}
	}
	for _, target := range []string{"http://evil.example/", "http://127.0.0.1:" + port + "/", "http://good.example:" + port + "/", "http://x@good.example/", "https://good.example/", "ftp://good.example/", "http://evil.example/http://good.example/"} {
		if got := s.talk("GET " + target + " HTTP/1.1\r\nHost: good.example\r\n\r\n"); !strings.HasPrefix(got, "403") && !strings.HasPrefix(got, "400") {
			t.Error(target, "gave", got)
		}
	}
	if n := arrived.Load(); n > 0 {
		t.Error("requests arrived:", n)
	}
	// Looking up a name is a way out too
	if len(s.names.list()) > 0 {
		t.Error("names were looked up:", s.names.list())
	}
	seen := map[Refusal]int{}
	for _, r := range s.refused {
		if seen[r]++; seen[r] > 1 {
			t.Error("told twice:", r)
		}
	}
	if seen[Refusal{"evil.example", NotListed}] != 1 || seen[Refusal{"good.example", Port}] != 1 {
		t.Error(s.refused)
	}
}

func TestNamesThatLeadHere(t *testing.T) {
	var arrived atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { arrived.Add(1) }))
	defer server.Close()
	for _, ip := range []string{"127.0.0.1", "::1", "0.0.0.0", "192.168.1.1", "169.254.169.254"} {
		s := set(t, Config{})
		s.filter.open = outside
		s.at("80", server.Listener.Addr())
		s.at("443", server.Listener.Addr())
		s.names = dns(t, func(string) netip.Addr { return netip.MustParseAddr(ip) })
		s.filter.dialer.Resolver = s.names.resolver()
		for _, text := range []string{"GET http://good.example/ HTTP/1.1\r\nHost: good.example\r\n\r\n", "CONNECT good.example:443 HTTP/1.1\r\nHost: x\r\n\r\n"} {
			if got := s.talk(text); !strings.HasPrefix(got, "403") || !strings.Contains(got, "local network") {
				t.Error(ip, got)
			}
		}
		if !slices.Equal(s.refused, []Refusal{{"good.example", Local}}) {
			t.Error(ip, s.refused)
		}
	}
	if arrived.Load() > 0 {
		t.Error("requests arrived")
	}
}

// The name of the connection says one website, and what goes through it is for another.
func TestTunnelsForSomethingElse(t *testing.T) {
	var arrived atomic.Int32
	page := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { arrived.Add(1) })
	secure, plain := httptest.NewTLSServer(page), httptest.NewServer(page)
	defer secure.Close()
	defer plain.Close()
	for name, try := range map[string]func(s *setting, c net.Conn){
		"another name": func(s *setting, c net.Conn) {
			other := s.client(secure.Client()).Transport.(*http.Transport).TLSClientConfig.Clone()
			other.ServerName = "example.com"
			handshake(c, other)
		},
		"no name": func(s *setting, c net.Conn) {
			other := s.client(secure.Client()).Transport.(*http.Transport).TLSClientConfig.Clone()
			other.ServerName, other.InsecureSkipVerify = "", true
			handshake(c, other)
		},
		"nothing": func(*setting, net.Conn) {},
		"no encryption": func(s *setting, c net.Conn) {
			io.WriteString(c, "GET / HTTP/1.1\r\nHost: good.example\r\n\r\n")
			io.Copy(io.Discard, c)
		},
	} {
		s := set(t, Config{})
		s.at("443", secure.Listener.Addr())
		if name == "no encryption" {
			s.at("443", plain.Listener.Addr())
		}
		c, err := net.Dial("tcp", s.proxy)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprint(c, "CONNECT good.example:443 HTTP/1.1\r\nHost: x\r\n\r\n")
		if line, err := bufio.NewReaderSize(io.LimitReader(c, 39), 39).ReadString('\n'); err != nil || !strings.Contains(line, "200") {
			t.Fatal(line, err)
		}
		try(s, c)
		c.Close()
		time.Sleep(50 * time.Millisecond)
		s.mu.Lock()
		want := []Refusal{{"good.example", Different}}
		if name == "nothing" {
			want = nil
		}
		if !slices.Equal(s.refused, want) {
			t.Error(name, s.refused)
		}
		s.mu.Unlock()
	}
	if arrived.Load() > 0 {
		t.Error("requests arrived")
	}
}

func TestAsk(t *testing.T) {
	var questions atomic.Int32
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "page") }))
	defer page.Close()
	answer := make(chan bool)
	s := set(t, Config{Ask: func(_ context.Context, name string) bool {
		questions.Add(1)
		return <-answer && name == "asked.example"
	}})
	s.at("80", page.Listener.Addr())
	c := s.client(http.DefaultClient)
	results := make(chan string)
	for range 5 {
		go func() { results <- read(c, "http://asked.example/") }()
	}
	time.Sleep(50 * time.Millisecond)
	answer <- true
	for range 5 {
		if got := <-results; got != "200 OK page" {
			t.Error(got)
		}
	}
	if read(c, "http://asked.example/"); questions.Load() != 1 {
		t.Error("questions:", questions.Load())
	}
	go func() { answer <- false }()
	for range 2 {
		if got := read(c, "http://other.example/"); !strings.HasPrefix(got, "403") {
			t.Error(got)
		}
	}
	if questions.Load() != 2 {
		t.Error("questions:", questions.Load())
	}
	if len(s.names.list()) == 0 || slices.Contains(s.names.list(), "other.example") {
		t.Error("looked up:", s.names.list())
	}
}

func TestForAgent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "mine") }))
	defer server.Close()
	var refused []Refusal
	commands, own := ForAgent(func(name string) bool { return name == "good.example" }, []string{"model.example"}, server.URL, func(r Refusal) { refused = append(refused, r) })
	for f, want := range map[*Filter]string{commands: "403", own: "200"} {
		w := httptest.NewRecorder()
		f.ServeHTTP(w, httptest.NewRequest("GET", server.URL+"/x", nil))
		if !strings.HasPrefix(fmt.Sprint(w.Code), want) {
			t.Error("CloudReady of the person:", w.Code, w.Body)
		}
	}
	if commands.config.Allowed("model.example") || !own.config.Allowed("model.example") || !commands.config.Allowed("good.example") || !own.config.Allowed("good.example") {
		t.Error("the lists")
	}
	for _, f := range []*Filter{commands, own} {
		f.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://evil.example/", nil))
	}
	if n := len(refused); n != 2 { // The address of the server, and evil.example once
		t.Error(refused)
	}
	_, own = ForAgent(func(string) bool { return false }, nil, "https://cloudready.dev", nil)
	if !own.config.Allowed("cloudready.dev") || len(own.config.Exact) > 0 {
		t.Error("CloudReady")
	}
}

func TestManyRefusals(t *testing.T) {
	s := set(t, Config{})
	for i := range 3 * most {
		s.filter.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", fmt.Sprintf("http://x%d.example/", i), nil))
	}
	if n := len(s.refused); n != most+1 || s.refused[most].Why != Many {
		t.Error(n, s.refused[n-1])
	}
}
