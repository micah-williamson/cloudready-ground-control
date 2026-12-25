//go:build darwin && cgo

package window

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTryCloses(t *testing.T) {
	w := New(Config{Folder: filepath.Join(t.TempDir(), "window"), Times: Times{Start: time.Minute, Open: 20 * time.Second, Idle: time.Minute},
		Act: func(_ Which, a Action) {}, Shown: func(Which, bool) {}, Lost: func(err error) { t.Error(err) }, Log: t.Logf})
	defer w.End()
	w.Show(State{Name: "sam-desktop"})
	if err := w.Open(Open{}); err != nil {
		t.Fatal(err)
	}
	minimizes := os.Getenv("TRY") == "minimize"
	bad, n := 0, 0
	for began := time.Now(); time.Since(began) < 4*time.Minute; n++ {
		if err := w.Open(Open{Settings: true}); err != nil {
			t.Fatal(err)
		}
		p := w.runs[Apart].view.(panel)
		on := func(do func()) {
			over := make(chan struct{})
			w.system.later(func() { do(); close(over) })
			<-over
		}
		wait := func(want bool, most time.Duration) bool {
			is := !want
			for until := time.Now().Add(most); time.Now().Before(until) && is != want; time.Sleep(20 * time.Millisecond) {
				on(func() { is = p.seen() })
			}
			return is == want
		}
		if minimizes {
			on(p.minimize)
			wait(false, 3*time.Second)
			w.Open(Open{Settings: true})
			wait(true, 3*time.Second)
		}
		rest := time.Duration(rand.Intn(500)) * time.Millisecond
		time.Sleep(rest)
		w.Close(Apart)
		wait(false, time.Second)
		time.Sleep(700 * time.Millisecond)
		var is bool
		var noted string
		on(func() { is = p.seen(); noted = p.noted() })
		if is {
			if bad++; bad <= 4 {
				t.Logf("BAD %d after %v: %s", n, rest, noted)
			}
			w.Open(Open{Settings: true})
			w.Close(Apart)
			time.Sleep(time.Second)
			on(func() { p.noted() })
		} else if n == 3 {
			t.Logf("GOOD %d after %v: %s", n, rest, noted)
		}
	}
	t.Logf("TOTAL %d of %d", bad, n)
}
