package docker

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleaning(t *testing.T) {
	if !Supported() {
		t.Skip("there is no Docker for agents on this system")
	}
	s, now := Store{filepath.Join(t.TempDir(), "docker")}, time.Now()
	s.Clean() // Nothing is there yet
	put := func(path string) {
		os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, make([]byte, 1000), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(s.Programs(), usual().name(), "runsc"))
	put(filepath.Join(s.Programs(), "of-before", "runsc"))
	put(filepath.Join(s.Programs(), unfinished+"1", "download"))
	outside := filepath.Join(t.TempDir(), "file")
	put(outside)
	for product, days := range map[string]int{"new": 0, "yesterday": 1, "week": 7, "old": 15} {
		images, err := s.Of(product)
		if err != nil {
			t.Fatal(err)
		}
		put(filepath.Join(images, usual().name(), "data"))
		put(filepath.Join(images, "of-before", "data"))
		put(filepath.Join(images, ".new-1", "data"))
		os.Symlink(filepath.Dir(outside), filepath.Join(images, "link")) // Agents write in there
		at := now.Add(-time.Duration(days) * 24 * time.Hour)
		os.Chtimes(images, at, at)
	}
	there := func(want ...string) {
		t.Helper()
		got, _ := filepath.Glob(filepath.Join(s.images(), "*"))
		if len(got) != len(want) {
			t.Error(got)
		}
		for _, w := range want {
			inside, _ := os.ReadDir(filepath.Join(s.images(), w))
			if len(inside) != 1 || inside[0].Name() != usual().name() {
				t.Error(w, inside)
			}
		}
	}
	s.clean(now, 1e6)
	there("new", "yesterday", "week")
	if all, _ := os.ReadDir(s.Programs()); len(all) != 1 {
		t.Error(all)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("a link led out of it", err)
	}
	s.clean(now, 2500)
	there("new", "yesterday")
	s.clean(now, 0)
	there()
	for _, product := range []string{"", "..", "a/b", "."} {
		if p, err := s.Of(product); err == nil {
			t.Error(product, p)
		}
	}
}
