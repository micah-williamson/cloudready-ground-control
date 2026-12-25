//go:build linux

package window_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/window"
	"github.com/oknormal/cloudready-outpost/internal/window/example"
)

const does = "WINDOW_TEST_DOES"

// The test program is also the window, when it is started as that. It needs no screen, and does what goes wrong in the test.
func TestMain(m *testing.M) {
	if what := os.Getenv(does); what != "" {
		stand(what)
		return
	}
	os.Exit(m.Run())
}

func stand(what string) {
	say := func(e window.Event) { window.Write(os.Stdout, e) }
	yes := true
	version := "1.2.3"
	switch what {
	case "ends":
		fmt.Fprintln(os.Stderr, "libwebkit2gtk-4.1.so.0: cannot open shared object file")
		os.Exit(1)
	case "says nothing":
		time.Sleep(time.Minute)
	case "is older":
		version = "1.2.2"
	}
	say(window.Event{Hello: &window.Hello{Version: version}})
	window.Read(os.Stdin, func(o window.Order) {
		if o.State != nil && what == "asks" {
			say(window.Event{Act: &window.Action{Do: window.Stop, ID: "start_9"}})
			say(window.Event{Act: &window.Action{Do: window.Stop, ID: "start_1"}})
		}
		if o.Close {
			say(window.Event{Open: new(bool), In: o.In})
		}
		if o.Open == nil {
			return
		}
		switch what {
		case "never opens":
			return
		case "says something else":
			fmt.Println(`{"act":{"do":"run","value":"ls"}}`)
			return
		}
		say(window.Event{Open: &yes, In: o.Open.In()})
		switch what {
		case "crashes":
			os.Exit(2)
		case "closes":
			say(window.Event{Open: new(bool)})
		}
	})
	if what == "doesn't end" {
		time.Sleep(time.Minute)
	}
}

// watch is what the rest of the program saw.
type watch struct {
	mu   sync.Mutex
	acts []window.Action
	open []bool // of the small one
	in   []window.Which
	lost []error
	logs []string
}

func (w *watch) saw(f func() bool) bool {
	for range 500 {
		w.mu.Lock()
		ok := f()
		w.mu.Unlock()
		if ok {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func with(t *testing.T, what string) (*window.Window, *watch) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if what == "is missing" {
		program += "-not"
	}
	saw := &watch{}
	w := window.New(window.Config{Program: program, Version: "1.2.3",
		Times: window.Times{Start: 2 * time.Second, Open: 300 * time.Millisecond, Idle: 200 * time.Millisecond},
		Environment: func() []string {
			if what == "has no screen" {
				return nil
			}
			return []string{does + "=" + what}
		},
		Act: func(_ window.Which, a window.Action) {
			saw.mu.Lock()
			defer saw.mu.Unlock()
			saw.acts = append(saw.acts, a)
		},
		Shown: func(in window.Which, open bool) {
			saw.mu.Lock()
			defer saw.mu.Unlock()
			if saw.in = append(saw.in, in); in == window.Small {
				saw.open = append(saw.open, open)
			}
		},
		Lost: func(err error) { saw.mu.Lock(); defer saw.mu.Unlock(); saw.lost = append(saw.lost, err) },
		Log: func(f string, v ...any) {
			saw.mu.Lock()
			defer saw.mu.Unlock()
			saw.logs = append(saw.logs, fmt.Sprintf(f, v...))
		},
	})
	w.Show(state("well"))
	t.Cleanup(w.End)
	return w, saw
}

// Where the window can't come up, the menu takes over at once, and only once.
func TestWithoutTheWindow(t *testing.T) {
	for what, why := range map[string]string{
		"is missing": "no such file", "has no screen": "no screen", "ends": "libwebkit2gtk-4.1.so.0", "is older": "1.2.2", "says nothing": "in time",
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w, saw := with(t, what)
			if err := w.Try(); err == nil || !strings.Contains(err.Error(), why) {
				t.Error(err)
			}
			if err := w.Open(window.Open{}); err == nil {
				t.Error("it opened")
			}
			if saw.mu.Lock(); len(saw.lost) != 1 {
				t.Errorf("lost %d times", len(saw.lost))
			}
			saw.mu.Unlock()
		})
	}
}

func TestWindowThatFails(t *testing.T) {
	for _, what := range []string{"never opens", "says something else"} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w, saw := with(t, what)
			if err := w.Try(); err != nil {
				t.Fatal(err)
			}
			for range 2 { // one that ended gets a second chance
				if err := w.Open(window.Open{}); err == nil {
					t.Error("it opened")
				}
			}
			if !saw.saw(func() bool { return len(saw.lost) == 1 }) {
				t.Errorf("lost %d times", len(saw.lost))
			}
			if len(saw.acts) > 0 {
				t.Errorf("did %v", saw.acts)
			}
		})
	}
	t.Run("crashes", func(t *testing.T) {
		t.Parallel()
		w, saw := with(t, "crashes")
		for i := range 2 {
			if err := w.Open(window.Open{}); err != nil {
				t.Fatal(i, err)
			}
			if !saw.saw(func() bool { return len(saw.logs) > i && len(saw.open) == 2*i+2 && !saw.open[2*i+1] }) {
				t.Fatal("nobody noticed that it ended", saw.open)
			}
		}
		if !saw.saw(func() bool { return len(saw.lost) == 1 }) {
			t.Error("the menu didn't come back")
		}
		if err := w.Open(window.Open{}); err == nil {
			t.Error("it opened a third time")
		}
	})
}

// It ends by itself some time after it was closed, and that isn't a failure.
func TestIdle(t *testing.T) {
	w, saw := with(t, "closes")
	for range 3 {
		if err := w.Open(window.Open{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(400 * time.Millisecond)
	}
	if saw.mu.Lock(); len(saw.lost)+len(saw.logs) > 0 {
		t.Error(saw.lost, saw.logs)
	}
	saw.mu.Unlock()

	w, saw = with(t, "stays")
	if err := w.Open(window.Open{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond) // open for longer than that
	if err := w.Open(window.Open{}); err != nil || len(saw.logs) > 0 {
		t.Error(err, saw.logs)
	}
}

// Its program goes on for as long as one of the two is open.
func TestIdleWithTwo(t *testing.T) {
	w, saw := with(t, "stays")
	for _, o := range []window.Open{{}, {Settings: true}} {
		if err := w.Open(o); err != nil {
			t.Fatal(err)
		}
	}
	w.Close(window.Small)
	time.Sleep(400 * time.Millisecond)
	if saw.mu.Lock(); fmt.Sprintf("%q", saw.in) != `["" "settings" ""]` {
		t.Errorf("%q", saw.in)
	}
	saw.mu.Unlock()
	w.Close(window.Apart)
	time.Sleep(400 * time.Millisecond) // it ended now, and starts again
	if err := w.Open(window.Open{Limit: true}); err != nil {
		t.Error(err)
	}
	if saw.mu.Lock(); fmt.Sprintf("%q", saw.in) != `["" "settings" "" "settings" "settings"]` || len(saw.logs)+len(saw.lost) > 0 {
		t.Errorf("%q %v", saw.in, saw.logs)
	}
	saw.mu.Unlock()
}

// A window that asks for something that it doesn't show gets nothing, and goes on.
func TestOnlyWhatItShows(t *testing.T) {
	w, saw := with(t, "asks")
	if err := w.Open(window.Open{}); err != nil {
		t.Fatal(err)
	}
	if !saw.saw(func() bool { return len(saw.acts) == 1 && len(saw.logs) == 1 }) || saw.acts[0].ID != "start_1" {
		t.Error(saw.acts, saw.logs)
	}
}

func TestEnd(t *testing.T) {
	w, saw := with(t, "doesn't end")
	if err := w.Open(window.Open{}); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	w.End()
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("it took %s", took)
	}
	if err := w.Open(window.Open{}); err == nil || len(saw.lost) > 0 {
		t.Error("after the end:", err, saw.lost)
	}
}

// The real window, on a screen of its own: it opens with every state. Where something in the page goes wrong, it has no size, and doesn't open.
func TestRealWindow(t *testing.T) {
	screen, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("Xvfb isn't installed, and this test needs a screen of its own")
	}
	program := filepath.Join(t.TempDir(), window.Program)
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.version=1.2.3", "-o", program, "../../cmd/outpost-window").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	number, says, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	x := exec.Command(screen, "-displayfd", "3", "-screen", "0", "1280x800x24", "-nolisten", "tcp", "-extension", "GLX")
	x.ExtraFiles = []*os.File{says}
	if err := x.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Process.Kill(); x.Wait() })
	says.Close()
	var display int
	if _, err := fmt.Fscan(number, &display); err != nil {
		t.Skipf("Xvfb doesn't start here: %v", err)
	}
	home := t.TempDir()
	saw := &watch{}
	w := window.New(window.Config{Program: program, Version: "1.2.3", Times: window.Usual,
		Environment: func() []string {
			env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_RUNTIME_DIR=" + home, "DISPLAY=:" + fmt.Sprint(display), "GDK_BACKEND=x11", "NO_AT_BRIDGE=1",
				"DBUS_SESSION_BUS_ADDRESS=unix:path=" + home + "/none"}
			if drivers := os.Getenv("__EGL_VENDOR_LIBRARY_FILENAMES"); drivers != "" { // an empty one means none
				env = append(env, "__EGL_VENDOR_LIBRARY_FILENAMES="+drivers)
			}
			return env
		},
		Act: func(_ window.Which, a window.Action) {
			saw.mu.Lock()
			defer saw.mu.Unlock()
			saw.acts = append(saw.acts, a)
		},
		Shown: func(window.Which, bool) {},
		Lost:  func(err error) { saw.mu.Lock(); defer saw.mu.Unlock(); saw.lost = append(saw.lost, err) },
		Log: func(f string, v ...any) {
			saw.mu.Lock()
			defer saw.mu.Unlock()
			saw.logs = append(saw.logs, fmt.Sprintf(f, v...))
		},
	})
	t.Cleanup(w.End)
	if err := w.Try(); err != nil {
		if strings.Contains(err.Error(), "cannot open shared object file") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	for _, e := range example.All() {
		w.Close(window.Apart) // so that it opens anew
		w.Show(e.State)
		o := e.Open
		if e.State.Question == nil {
			o.At = &window.Point{X: 1200, Y: 780}
		}
		if err := w.Open(o); err != nil {
			t.Fatalf("%s: %v", e.Name, err)
		}
	}
	w.End()
	if len(saw.acts)+len(saw.lost)+len(saw.logs) > 0 {
		t.Error(saw.acts, saw.lost, saw.logs)
	}
}
