package docker

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// room is what the images of an agent can take while it runs, and kept how much of that stays for the next one.
	room = 20 << 30
	kept = 10 << 30
	// all is for the images of all products together, and unused how long those of a product stay.
	all    = 30 << 30
	unused = 14 * 24 * time.Hour
)

// Store is the folder for all of this on the computer. No agent gets into it, besides what is mounted for it.
type Store struct{ Folder string }

func (s Store) Programs() string { return filepath.Join(s.Folder, "programs") }
func (s Store) images() string   { return filepath.Join(s.Folder, "images") }

var plain = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// Of gives the folder with the images of a product, and makes it and the one for the programs. Its agents write there.
func (s Store) Of(product string) (string, error) {
	if !plain.MatchString(product) {
		return "", fs.ErrInvalid
	}
	images := filepath.Join(s.images(), product)
	for _, p := range []string{s.Programs(), images} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return "", err
		}
	}
	now := time.Now()
	return images, os.Chtimes(images, now, now)
}

// Clean deletes images that weren't used for long or are too many, those that were used last at the end, and programs of other versions of Outpost.
// Never call it while agents run.
func (s Store) Clean() {
	s.clean(time.Now(), all)
}

func (s Store) clean(now time.Time, most int64) {
	programs, _ := os.ReadDir(s.Programs())
	for _, e := range programs {
		if !Supported() || e.Name() != usual().name() && e.Name() != others().name() {
			os.RemoveAll(filepath.Join(s.Programs(), e.Name()))
		}
	}
	type one struct {
		path string
		used time.Time
		size int64
	}
	list := []one{}
	entries, _ := os.ReadDir(s.images())
	for _, e := range entries {
		o := one{path: filepath.Join(s.images(), e.Name())}
		if info, err := e.Info(); err == nil {
			o.used = info.ModTime()
		}
		saved, _ := os.ReadDir(o.path)
		for _, v := range saved {
			// What an agent didn't finish, or another version of Outpost saved
			if !Supported() || strings.HasPrefix(v.Name(), ".") || v.Name() != usual().name() {
				os.RemoveAll(filepath.Join(o.path, v.Name()))
			}
		}
		o.size = size(o.path)
		os.Chtimes(o.path, o.used, o.used) // deleting something in it counts as a change
		list = append(list, o)
	}
	slices.SortFunc(list, func(a, b one) int { return b.used.Compare(a.used) })
	sum := int64(0)
	for _, o := range list {
		if sum += o.size; sum > most || now.Sub(o.used) > unused {
			os.RemoveAll(o.path)
			sum -= o.size
		}
	}
}

// size is how much of the disk a folder takes. It follows no links.
func size(folder string) (sum int64) {
	filepath.WalkDir(folder, func(_ string, d fs.DirEntry, err error) error {
		if err == nil {
			if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
				sum += info.Size()
			}
		}
		return nil
	})
	return sum
}
