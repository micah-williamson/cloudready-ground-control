package moves

import (
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/private"
)

// Journal is the file in which moves are written down. Only one program can use it at a time.
type Journal struct {
	File string
	// Settle is what else has to change once all is in the new place, such as the folder in the settings. It can come twice for the same record. When it
	// fails, all goes back.
	Settle func(Record) error

	// step is called after each single step, for tests that end the program there.
	step func(string)
}

// most is how many moves can be undone. The oldest is forgotten first.
const most = 50

type kept struct {
	// Now is the one that isn't finished.
	Now  *Record  `json:"now"`
	Past []Record `json:"past"` // the last one at the end
}

func (j Journal) read() (k kept, err error) {
	data, err := private.Read(j.File, 32<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return kept{}, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &k, json.RejectUnknownMembers(true))
	}
	if err != nil {
		return kept{}, fmt.Errorf("the list of moved projects in %s can't be read: %w", show(j.File), err)
	}
	return k, nil
}

func (j Journal) write(k kept) error {
	data, err := json.Marshal(k, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	if err := private.Write(j.File, data); err != nil {
		return err
	}
	settle(filepath.Dir(j.File))
	j.did("written down")
	return nil
}

func (j Journal) did(what string) {
	if j.step != nil {
		j.step(what)
	}
}

// Past gives the moves that could be undone, the last one first.
func (j Journal) Past() ([]Record, error) {
	k, err := j.read()
	slices.Reverse(k.Past)
	return k.Past, err
}

// Unfinished gives the move that was stopped in the middle, or nil.
func (j Journal) Unfinished() (*Record, error) {
	k, err := j.read()
	return k.Now, err
}

var errUnfinished = errors.New("an earlier move isn't finished yet")

// Move moves the projects of a plan with these ids. It gives an InTheWay when it moved nothing because of something that the person can change. `before` is
// the folder that the product had. An error with Unfinished afterwards says that some of it couldn't go back.
func (j Journal) Move(ctx context.Context, plan Plan, ids []string, before string) (Record, error) {
	r := Record{ID: rand.Text(), At: time.Now().Round(time.Second), Product: plan.Product.ID, Name: plan.Product.Name, From: plan.From, To: plan.To, Before: before}
	if plan.Cant != "" {
		return r, &InTheWay{[]string{plan.Cant}}
	}
	if err := r.choose(ctx, plan.Projects, ids); err != nil {
		return r, err
	}
	return j.do(ctx, r)
}

var errChanged = errors.New("the projects are different now. Look at the list again")

// choose takes projects into a record, when each still is what the person saw.
func (r *Record) choose(ctx context.Context, all []Project, ids []string) error {
	now, err := Look(ctx, r.From, r.To, Product{}, nil)
	if err != nil {
		return err
	}
	for _, id := range ids {
		same := func(p Project) bool { return p.ID == id }
		i, is := slices.IndexFunc(all, same), slices.IndexFunc(now.Projects, same)
		if i < 0 || is < 0 || !slices.Equal(all[i].Folders, now.Projects[is].Folders) || slices.Contains(r.Projects, id) {
			return errChanged
		}
		r.take(all[i])
	}
	if len(r.Projects) == 0 {
		return errors.New("no project was chosen")
	}
	return nil
}

func (r *Record) take(p Project) {
	r.Projects = append(r.Projects, p.ID)
	for _, path := range p.Folders {
		r.Folders = append(r.Folders, Folder{Path: filepath.FromSlash(below(r.From, path))})
	}
}

// Undo brings back what came with a move, with the worktrees that its repositories have now. What came into the folder since then stays there.
func (j Journal) Undo(ctx context.Context, id string) (Record, error) {
	k, err := j.read()
	if err != nil {
		return Record{}, err
	}
	i := slices.IndexFunc(k.Past, func(r Record) bool { return r.ID == id })
	if i < 0 {
		return Record{}, errors.New("that move can't be undone any more")
	}
	was := k.Past[i]
	r := Record{ID: rand.Text(), At: time.Now().Round(time.Second), Product: was.Product, Name: was.Name, From: was.To, To: was.From, Undoes: was.ID, Before: was.Before}
	if err := os.MkdirAll(r.To, 0o755); err != nil { // the folder of before can be gone, when nothing was left in it
		return r, err
	}
	plan, err := Look(ctx, r.From, r.To, Product{}, nil)
	if err != nil {
		return r, err
	}
	came := map[string]bool{}
	for _, f := range was.Folders {
		if is, err := identity(filepath.Join(r.From, f.Path)); err == nil && is == f.Is {
			came[filepath.Join(r.From, f.Path)] = true
		}
	}
	for _, p := range plan.Projects {
		if slices.ContainsFunc(p.Folders, func(path string) bool { return came[path] }) {
			r.take(p)
		}
	}
	if len(r.Projects) == 0 {
		return r, &InTheWay{[]string{fmt.Sprintf("None of the projects is in %s any more.", show(r.From))}}
	}
	return j.do(ctx, r)
}

// do looks at everything, and then moves all of it, or nothing.
func (j Journal) do(ctx context.Context, r Record) (Record, error) {
	k, err := j.read()
	if err != nil {
		return r, err
	}
	if k.Now != nil {
		return r, errUnfinished
	}
	if err := check(ctx, &r); err != nil {
		return r, err
	}
	// From here on nothing stops it, because half of it is worse than all or nothing
	ctx = context.WithoutCancel(ctx)
	r.State, k.Now = Moving, &r
	if err := j.write(k); err != nil {
		return r, err
	}
	err = j.forward(ctx, k)
	if err == nil {
		r.State = Moved
		if err = j.write(k); err != nil {
			r.State = Moving // that is what is written down
		}
	}
	if err == nil {
		settled, failed := j.finish(k)
		if settled { // when only the last line couldn't be written, Recover does that
			return r, nil
		}
		err = failed
	}
	return r, errors.Join(err, j.back(ctx, k))
}

func (j Journal) forward(ctx context.Context, k kept) error {
	r := k.Now
	for _, path := range r.Made {
		if err := os.Mkdir(path, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		settle(filepath.Dir(path))
		j.did("folder made")
	}
	for i, f := range r.Folders {
		r.Began = i + 1
		if err := j.write(k); err != nil {
			return err
		}
		from, to := filepath.Join(r.From, f.Path), filepath.Join(r.To, f.Path)
		if err := f.same(from, to); err != nil {
			return err
		}
		if err := rename(from, to); err != nil {
			return err
		}
		r.settle(f)
		j.did("moved")
	}
	if err := r.repair(ctx, r.where); err != nil {
		return err
	}
	j.did("repaired")
	return nil
}

// same makes sure that it is still the folder that was looked at, and that no link leads elsewhere by now: an agent can work around it.
func (f Folder) same(from, to string) error {
	if is, err := identity(from); err != nil || is != f.Is {
		return fmt.Errorf("%s isn’t the same folder any more", show(from))
	}
	for _, path := range []string{from, filepath.Dir(to)} {
		if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
			return fmt.Errorf("%s leads somewhere else now", show(path))
		}
	}
	return nil
}

func (r *Record) settle(f Folder) {
	settle(filepath.Dir(filepath.Join(r.From, f.Path)))
	settle(filepath.Dir(filepath.Join(r.To, f.Path)))
}

// finish is what is left when all is in the new place. Once that is settled, nothing may go back.
func (j Journal) finish(k kept) (settled bool, err error) {
	if j.Settle != nil {
		if err := j.Settle(*k.Now); err != nil {
			return false, err
		}
		j.did("settled")
	}
	r := *k.Now
	r.State, k.Now = Done, nil
	if i := slices.IndexFunc(k.Past, func(one Record) bool { return one.ID == r.Undoes }); i >= 0 {
		for _, path := range slices.Backward(k.Past[i].Made) {
			os.Remove(path) // only when it is empty
		}
		k.Past = slices.Delete(k.Past, i, i+1)
	} else if r.Undoes == "" {
		k.Past = append(k.Past, r)
		k.Past = k.Past[max(0, len(k.Past)-most):]
	}
	return true, j.write(k)
}

// back brings back all that was moved. What can't go back stays where it is, and then the record stays unfinished.
func (j Journal) back(ctx context.Context, k kept) error {
	r := k.Now
	moved := r.State == Moved
	r.State = Back
	if err := j.write(k); err != nil && moved { // Recover would still go on with it. Otherwise it takes back whatever was begun, also without this line
		r.State = Moved
		return err
	}
	var failed []error
	stay := map[string]bool{}
	for _, f := range slices.Backward(r.Folders[:r.Began]) {
		from, to := filepath.Join(r.From, f.Path), filepath.Join(r.To, f.Path)
		if is, err := identity(from); err == nil && is == f.Is { // it is there again, or never went
			continue
		}
		is, err := identity(to)
		if err == nil && is != f.Is {
			err = fs.ErrNotExist
		}
		if err == nil {
			err = rename(to, from)
		}
		if err != nil {
			stay[f.Path] = true
			if link, ok := errors.AsType[*os.LinkError](err); ok { // the paths are said here
				err = link.Err
			}
			failed = append(failed, fmt.Errorf("%s couldn't go back to %s: %w", show(to), show(from), err))
			continue
		}
		r.settle(f)
		j.did("moved back")
	}
	if r.Began > 0 {
		err := r.repair(ctx, func(path string) string {
			if f := r.folder(path); f != "" && !stay[f] {
				return path
			}
			return r.where(path)
		})
		if err != nil {
			failed = append(failed, err)
		}
		j.did("repaired")
	}
	if len(failed) > 0 {
		return errors.Join(failed...)
	}
	for _, path := range slices.Backward(r.Made) {
		os.Remove(path) // only when it is empty
	}
	j.did("folders taken away")
	k.Now = nil
	return j.write(k)
}

// Recover finishes a move that was stopped in the middle, such as by a crash, or takes it back. It gives nil when there was none. When it can't do either,
// the record stays, and it can be tried again.
func (j Journal) Recover(ctx context.Context) (*Record, error) {
	k, err := j.read()
	if err != nil || k.Now == nil {
		return nil, err
	}
	r := k.Now
	if r.State == Moved {
		var settled bool
		if settled, err = j.finish(k); settled {
			r.State = Done
			return r, err
		}
	}
	if failed := j.back(ctx, k); failed != nil {
		return r, failed
	}
	return r, nil
}
