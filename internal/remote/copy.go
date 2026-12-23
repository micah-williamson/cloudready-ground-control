package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// A repository in the folder of a product can be written to by commands of the agent. A link in there can lead to any file of the person, and so can
// a list of other places with objects (objects/info/alternates). git follows both, and says in its errors what it found. So git never looks at it
// outside of the sandbox. It looks at a copy, which has nothing but branches, tags and objects that really are in that repository.

var (
	loose = regexp.MustCompile(`^objects/[0-9a-f]{2}/[0-9a-f]{38}([0-9a-f]{24})?$`)
	pack  = regexp.MustCompile(`^objects/pack/pack-[0-9a-f]+\.(pack|idx|rev)$`)
)

// largestRef is the most that a file for one branch or tag can have. It has 41 or 65 characters, or the name of another one.
const largestRef = 4 << 10

// copied makes the copy, or brings it up to date, and says where it is. The lock has to be held.
func (r *Remotes) copied(ctx context.Context, f folder) (string, error) {
	from, err := os.OpenRoot(f.repository)
	if err != nil {
		return "", err
	}
	defer from.Close()
	if is, err := from.Stat("."); err != nil || !os.SameFile(is, f.is) {
		return "", errors.New("the repository isn't the one that was there when you started")
	}
	to := filepath.Join(r.own, "copy-"+filepath.Base(r.path(f)))
	tables := false
	if info, err := from.Lstat("reftable"); err == nil && info.IsDir() {
		tables = true
	}
	if _, err := os.Stat(to); err != nil {
		init := []string{"init", "--quiet", "--bare", "--template=", "--object-format=" + f.format}
		if tables {
			init = append(init, "--ref-format=reftable")
		}
		if _, err := r.git(ctx, "", append(init, to)...); err != nil {
			os.RemoveAll(to)
			return "", err
		}
	}
	// First what names objects, then the objects: whatever is written meanwhile, none is missing. And what is loose before the packs that it can go into
	for _, name := range []string{"packed-refs", "shallow", "refs", "reftable"} {
		if err := os.RemoveAll(filepath.Join(to, name)); err != nil {
			return "", err
		}
	}
	if err := os.Mkdir(filepath.Join(to, "refs"), 0o700); err != nil {
		return "", err
	}
	for _, name := range []string{"packed-refs", "shallow"} {
		if err := take(from, name, filepath.Join(to, name), 1<<30); err != nil {
			return "", err
		}
	}
	names := []string{"refs", "objects", "objects/pack"}
	if tables {
		names = append([]string{"reftable"}, names...)
	}
	for _, top := range names {
		err := fs.WalkDir(from.FS(), top, func(name string, e fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, fs.ErrNotExist) {
				return nil // git took it away meanwhile
			}
			if err != nil {
				return err
			}
			if e.IsDir() {
				if top == "objects" && name != top && len(path.Base(name)) != 2 {
					return fs.SkipDir
				}
				return nil
			}
			at := filepath.Join(to, filepath.FromSlash(name))
			switch {
			case !e.Type().IsRegular():
				return nil
			case top == "refs":
				return take(from, name, at, largestRef)
			case top == "reftable":
				return take(from, name, at, 1<<30)
			case loose.MatchString(name), pack.MatchString(name):
				if _, err := os.Lstat(at); err == nil {
					return nil // an object never changes
				}
				return r.share(from, f.repository, name, at)
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	return to, nil
}

// share gives the copy a file with objects without needing the space again, where that is possible.
func (r *Remotes) share(from *os.Root, repository, name, at string) error {
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return err
	}
	if os.Link(filepath.Join(repository, filepath.FromSlash(name)), at) == nil {
		// A folder on the way can have become a link meanwhile. Then it is another file than the one in the repository
		got, err := os.Lstat(at)
		is, missing := from.Lstat(name)
		if err == nil && missing == nil && got.Mode().IsRegular() && os.SameFile(got, is) {
			return nil
		}
		if err := os.Remove(at); err != nil {
			return err
		}
	}
	return take(from, name, at, 1<<62)
}

// take copies one file, when it is one. What is gone meanwhile is left out.
func take(from *os.Root, name, at string, most int64) error {
	// Looked at first, because opening a pipe would wait for ever
	if info, err := from.Lstat(name); err != nil || !info.Mode().IsRegular() {
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	in, err := from.OpenFile(name, os.O_RDONLY|nonblock, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > most {
		return fmt.Errorf("%s in the repository isn't what git writes there", name)
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return err
	}
	// With another name first, so that half of it never counts
	out, err := os.CreateTemp(filepath.Dir(at), "part-")
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(in, most))
	if err = errors.Join(err, out.Close()); err == nil {
		err = os.Rename(out.Name(), at)
	}
	if err != nil {
		os.Remove(out.Name())
	}
	return err
}

// regular says whether something is a file, also at the end of a link. git would wait for ever for a pipe.
func regular(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.Mode().IsRegular()
}

// formatOf is how a repository names its objects.
func formatOf(said string) string {
	if strings.EqualFold(strings.TrimSpace(said), "sha256") {
		return "sha256"
	}
	return "sha1"
}
