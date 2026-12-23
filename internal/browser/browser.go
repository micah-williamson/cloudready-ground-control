// Package browser shows a page of an agent to the person, in a window that has a sandbox of its own. README.md says what holds.
//
//	browser.go    when a window opens, and what an agent can ask for
//	gate.go       the only way out of the window, which decides about each connection
//	control.go    opens and changes pages in the browser, over its DevTools
//	find.go       which browser
//	linux.go      its sandbox on Linux, with x11.go and wayland.go for the screen
//	darwin.go     its sandbox on a Mac, with the profile in seatbelt.go
//	run.go        starts and ends the sandbox
//	policy.go     arguments and settings of the browser
//	inside.go     the part that runs in the sandbox
//
// An agent gives the number of a port, and nothing else. All that counts is in Config, which comes from the settings on this computer.
//
//	func main() { sandbox.Hook(); browser.Hook(); … }
//
//	b := browser.New(config)
//	b.Attach(box)                 // the agent runs. box has its servers
//	text, err := b.Show(port)     // the agent asks
//	b.Heard()                     // the person wrote in the chat
//	b.Open()                      // the person pressed "Open page"
//	b.Detach()                    // the agent ended, and its window with it
package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

// Config is what the person chose, and what a window needs.
type Config struct {
	// Dir is an empty folder for each window. Agents must not get at it.
	Dir string
	// Localhost is Never, settings.OwnPorts or settings.AllPorts, and Internet is Never, Ask or Allow. Anything else counts as Never.
	Localhost, Internet protocol.Permission
	// Ask has the person decide about a website. It ends when the window does.
	Ask func(ctx context.Context, website string) (bool, error)
	Log func(format string, values ...any)
	// Screen gives the variables with which a program finds the screen, or nil when there is none.
	Screen func() []string
	// Closed are paths that a window must not see, besides the home folder. It is checked at each start.
	Closed []string
	// Helper is this program, and Program a browser. Only tests set them.
	Helper, Program string
}

// Server has the ports of an agent, and connects to them. It is a sandbox.Box.
type Server interface {
	Ports() []int
	Dial(ctx context.Context, port int) (net.Conn, error)
}

// ErrNone says that a window can't have a sandbox on this system. Then there is no window at all.
var ErrNone = errors.New("Ground Control has no guarded browser on this system")

// ErrClosed is what an agent hears after the person closed the window.
var ErrClosed = errors.New("the person closed the window, so it stays closed. You can open it again after they write in the chat, and they can with \"Open page\" in the menu of Ground Control. Don't try again until then")

// often is the shortest time between two changes of a page that an agent can make.
const often = 5 * time.Second

// window is one that is open.
type window interface {
	// visit shows the page on a port, without taking the keyboard. When a page of that port is there already, it loads that again.
	visit(port int) error
	// front brings the window to the front.
	front() error
	// gone closes when the window is gone, whoever closed it.
	gone() <-chan struct{}
	close()
}

// Browser is the one window that an agent can have.
type Browser struct {
	config Config
	start  func(context.Context, Config, Server, int) (window, error)

	opening sync.Mutex // one at a time. The others wait, and find the window open then
	mu      sync.Mutex
	server  Server
	life    context.Context
	end     context.CancelFunc
	window  window
	cleared chan struct{} // closes when nothing of the window is left
	closed  bool          // by the person, who hasn't written since
	port    int           // the last one that was asked for
	visited time.Time
}

func New(c Config) *Browser {
	if runtime.GOOS != "linux" { // other programs can reach the gate there
		c.Internet = protocol.Never
	}
	return &Browser{config: c, start: start}
}

// Attach says that the agent runs.
func (b *Browser) Attach(s Server) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.server = s
	b.life, b.end = context.WithCancel(context.Background())
}

// Detach closes the window, because the agent ended. That the person closed it before still counts for the next one in the same chat.
func (b *Browser) Detach() {
	b.mu.Lock()
	if b.end != nil {
		b.end()
	}
	b.server = nil
	b.mu.Unlock()
	b.opening.Lock() // one that is about to open ends first
	defer b.opening.Unlock()
	b.mu.Lock()
	w, cleared := b.window, b.cleared
	b.mu.Unlock()
	if w != nil {
		w.close()
		<-cleared
	}
}

// Heard says that the person wrote in the chat.
func (b *Browser) Heard() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = false
}

// Asked says whether there is a page that Open can show.
func (b *Browser) Asked() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.port != 0 && b.server != nil
}

// Show is for the agent. What it returns, also as an error, is written for the agent.
func (b *Browser) Show(port int) (string, error) { return b.show(port, false) }

// Open is for the person. It also opens a window that they closed.
func (b *Browser) Open() error {
	b.mu.Lock()
	port := b.port
	b.mu.Unlock()
	_, err := b.show(port, true)
	return err
}

func (b *Browser) show(port int, person bool) (string, error) {
	b.opening.Lock()
	defer b.opening.Unlock()
	b.settle()
	b.mu.Lock()
	server, life, w := b.server, b.life, b.window
	if server == nil {
		b.mu.Unlock()
		return "", errors.New("the agent doesn't run")
	}
	if !slices.Contains(server.Ports(), port) {
		b.mu.Unlock()
		return "", fmt.Errorf("%d isn't one of your ports. They are in GROUND_CONTROL_PORTS", port)
	}
	b.port = port
	if person {
		b.closed = false
	}
	closed, soon := b.closed, time.Since(b.visited) < often
	b.mu.Unlock()
	if closed {
		return "", ErrClosed
	}
	if w != nil {
		if person {
			return "", w.front()
		}
		if soon {
			return "The window is open. It was loaded a moment ago, so this did nothing.", nil
		}
		if err := w.visit(port); err != nil {
			b.config.Log("The page in the window couldn't be changed: %v", err)
			return "", errors.New("the window is open, but the page couldn't be changed")
		}
		b.now()
		return fmt.Sprintf("The window is open, and shows port %d.", port), nil
	}
	ctx, done := context.WithTimeout(life, 45*time.Second)
	defer done()
	c, err := server.Dial(ctx, port)
	if err != nil {
		return "", fmt.Errorf("nothing answers on port %d. Start the server first, on 127.0.0.1", port)
	}
	c.Close()
	if err := os.RemoveAll(b.config.Dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(b.config.Dir, 0o700); err != nil {
		return "", err
	}
	w, err = b.start(ctx, b.config, server, port)
	if err != nil {
		os.RemoveAll(b.config.Dir)
		b.config.Log("The window for a page couldn't be opened: %v", err)
		var p Problem
		if errors.As(err, &p) || errors.Is(err, ErrNone) {
			return "", fmt.Errorf("the window can't be opened on this computer: %w. Tell the person", err)
		}
		return "", errors.New("the window couldn't be opened. The log of Ground Control says why")
	}
	b.config.Log("Opened a window with the page on port %d", port)
	cleared := make(chan struct{})
	b.mu.Lock()
	b.window, b.cleared = w, cleared
	b.mu.Unlock()
	b.now()
	if life.Err() != nil {
		w.close()
	}
	go func() {
		defer close(cleared)
		<-w.gone()
		w.close()
		os.RemoveAll(b.config.Dir)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.window = nil
		if life.Err() == nil { // also after a crash: otherwise it could come back again and again
			b.closed = true
			b.config.Log("The window was closed")
		}
	}()
	if person {
		w.front()
	}
	return fmt.Sprintf("The window is open, and shows port %d. It only reaches %s.", port, b.reach()), nil
}

// settle waits for a window that was just closed, so that nothing takes it for an open one.
func (b *Browser) settle() {
	b.mu.Lock()
	w, cleared := b.window, b.cleared
	b.mu.Unlock()
	if w == nil {
		return
	}
	select {
	case <-w.gone():
		<-cleared
	default:
	}
}

func (b *Browser) now() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.visited = time.Now()
}

func (b *Browser) reach() string {
	switch b.config.Internet {
	case protocol.Allow:
		return "your ports and websites"
	case protocol.Ask:
		return "your ports, and websites that the person allows"
	}
	return "your ports, and no website. So fonts and scripts have to be on your server"
}

// Problem is why there can't be a window here, for the person.
type Problem string

func (p Problem) Error() string { return string(p) }
