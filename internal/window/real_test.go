//go:build windows || (darwin && cgo)

package window

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The window with the web view of this system. It comes up on the screen for a moment.
func TestRealWindow(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "window")
	if err := os.MkdirAll(filepath.Join(folder, "left from before"), 0o700); err != nil {
		t.Fatal(err)
	}
	acts, lost := make(chan Action, 10), make(chan error, 1)
	w := New(Config{Folder: folder, Times: Times{Start: time.Minute, Open: 20 * time.Second, Idle: time.Minute},
		Act: func(a Action) { acts <- a }, Shown: func(bool) {}, Lost: func(err error) { lost <- err }, Log: t.Logf})
	defer w.End()
	w.Show(State{Name: "sam-desktop", Products: []Product{{Name: "Orchard", Agents: []Agent{{ID: "start_1", Name: "Console agent, Orchard", Chat: true}}}}})
	began := time.Now()
	if err := w.Try(); err != nil {
		if skipReal(err) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	started := time.Since(began)
	p := w.runs
	run := func(script string) { w.system.later(func() { p.view.run(script) }) }
	on := func(do func()) {
		over := make(chan struct{})
		w.system.later(func() { do(); close(over) })
		<-over
	}
	press := func(after string) {
		t.Helper()
		run("document.querySelector('.line .btn').click()")
		select {
		case a := <-acts:
			if a.Do != Stop || a.ID != "start_1" {
				t.Error(a)
			}
		case err := <-lost:
			t.Fatal(err)
		case <-time.After(20 * time.Second):
			t.Fatal("nothing came from the page ", after)
		}
	}
	icon := Open{At: &Point{X: 300, Y: 0}, Toggle: true}
	began = time.Now()
	if err := w.Open(icon); err != nil {
		t.Fatal(err)
	}
	t.Logf("measured: the web view started in %v, and the window opened in %v", started.Round(time.Millisecond), time.Since(began).Round(time.Millisecond))
	press("")
	on(func() {
		if !p.shown || p.size.W != 400 || p.size.H < 100 {
			t.Error(p.shown, p.size)
		}
	})

	// It goes nowhere, opens nothing and keeps nothing
	for _, script := range []string{"location.href = 'https://example.com/'", "open('https://example.com/')", "alert('no')",
		"document.body.append(Object.assign(document.createElement('iframe'), { src: 'https://example.com/' }))"} {
		run(script)
		time.Sleep(200 * time.Millisecond)
		press("after " + script)
	}
	for _, script := range []string{"localStorage.x = 1", "indexedDB.open('x').onsuccess = () => { throw 0 }", "document.cookie = 'x=1'; if (document.cookie) throw 0", "eval('1')"} {
		run("try { " + script + "; document.querySelector('.line .btn').textContent = 'kept' } catch {}")
	}
	press("")

	w.Open(Open{}) // with a frame
	press("")
	on(func() { p.close() })
	if err := w.Open(icon); err != nil {
		t.Error(err)
	}
	press("")
	began = time.Now()
	w.End()
	t.Logf("measured: it ended in %v", time.Since(began).Round(time.Millisecond))
	if _, err := os.Stat(folder); runtime.GOOS == "windows" && !errors.Is(err, os.ErrNotExist) { // only Windows uses it
		left, _ := filepath.Glob(filepath.Join(folder, "*"))
		t.Errorf("its folder is still there: %v %s", err, strings.Join(left, " "))
	}
	if w.Open(icon) == nil {
		t.Error("it opened after the end")
	}
}
