package sandbox

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/oknormal/cloudready-ground-control/internal/sandbox/fence"
)

// Folders of a Git folder that are used a lot, and have nothing in them that runs.
var quick = []string{"objects", "lfs", "refs"}

// planned works out which mounts protect the projects.
func (b *box) planned() (m mounts, err error) {
	m.Shared = append([]string{b.Folder}, b.outside()...)
	steps := map[string]step{}
	add := func(s step) { steps[s.Path] = s }

	// The Git folder of a submodule is in that of its repository
	all := b.gitFolders()
	for _, git := range all { // The outer ones come first
		outer := slices.IndexFunc(m.Fences, func(f fence.Folder) bool { return within(git, f.Path) })
		if outer < 0 {
			outer = len(m.Fences)
			m.Fences = append(m.Fences, fence.Folder{Path: git})
			add(step{behind, git, outer})
		}
		f := &m.Fences[outer]
		for _, name := range gitNames {
			f.Keep = append(f.Keep, slashed(f.Path, filepath.Join(git, name)))
		}
		for _, name := range treeNames { // Also in those that somebody makes while the agent runs. Its own it can change
			f.Keep = append(f.Keep, slashed(f.Path, filepath.Join(git, "worktrees", "*", name)))
		}
		for _, name := range quick {
			if p := filepath.Join(git, name); real(git, p) && folder(p) {
				add(step{direct, p, 0})
			}
		}
	}
	for _, s := range b.inGitNow() {
		for _, name := range s.names {
			b.closed(filepath.Join(s.dir, name))
		}
	}
	b.fixed = map[string]os.FileInfo{}
	for _, s := range b.inRoots() {
		if s.dir == s.base { // Files beside the code
			for _, name := range s.names {
				p := filepath.Join(s.dir, name)
				info, err := os.Lstat(p)
				if err != nil {
					b.risky = append(b.risky, p)
				} else if info.Mode().IsRegular() {
					b.closed(p)
					b.fixed[p] = info
					add(step{fixed, p, 0})
				} else {
					b.closed(p)
				}
			}
			continue
		}
		// The first folder on the way, such as .claude
		name, _, _ := strings.Cut(slashed(s.base, s.dir), "/")
		at := filepath.Join(s.base, name)
		if !real(s.base, at) || !folder(at) {
			for _, name := range s.names {
				b.risky = append(b.risky, filepath.Join(s.dir, name))
			}
			continue
		}
		i := slices.IndexFunc(m.Fences, func(f fence.Folder) bool { return f.Path == at })
		if i < 0 {
			i = len(m.Fences)
			m.Fences = append(m.Fences, fence.Folder{Path: at})
			add(step{behind, at, i})
		}
		for _, name := range s.names {
			m.Fences[i].Keep = append(m.Fences[i].Keep, slashed(at, filepath.Join(s.dir, name)))
			b.closed(filepath.Join(s.dir, name))
		}
	}
	// Whole projects can be in .claude/worktrees
	for _, f := range m.Fences {
		if slices.Contains(all, f.Path) {
			continue
		}
		entries, _ := os.ReadDir(f.Path)
		for _, e := range entries {
			if e.IsDir() && !f.Touches(e.Name()) {
				add(step{direct, filepath.Join(f.Path, e.Name()), 0})
			}
		}
	}
	m.Files = b.Mounts.Files
	for _, f := range m.Fences {
		if b.fixed[f.Path], err = os.Lstat(f.Path); err != nil {
			return m, err
		}
	}
	// A mount can't be renamed, but what it is in can. A fence takes care of that by itself
	fenced := func(p string) bool {
		for ; within(p, b.Folder); p = filepath.Dir(p) {
			if s, ok := steps[p]; ok && s.Kind != still {
				return s.Kind == behind
			}
		}
		return false
	}
	for _, s := range slices.Collect(maps.Values(steps)) {
		base := top(m.Shared, s.Path)
		for up := filepath.Dir(s.Path); up != base && within(up, base); up = filepath.Dir(up) {
			if _, ok := steps[up]; !ok && !fenced(up) {
				steps[up] = step{still, up, 0}
			}
		}
	}
	for _, s := range steps {
		m.Steps = append(m.Steps, s)
	}
	slices.SortFunc(m.Steps, func(a, b step) int {
		return slices.Compare(strings.Split(a.Path, "/"), strings.Split(b.Path, "/"))
	})
	if len(m.Steps) > mostMounts {
		return m, fmt.Errorf("there is too much to protect in %s: it would take %d mounts, and %d are possible. Choose a smaller folder", b.Folder, len(m.Steps), mostMounts)
	}
	return m, nil
}

// --- What runs in sandbox-net, before there is a box ---

func through(fd int) string { return "/proc/self/fd/" + strconv.Itoa(fd) }

// make protects everything. The end of `keeper` closes when what answers for it has ended.
func (m mounts) make(dir string) (keeper *os.File, err error) {
	sources := map[string]int{}
	defer func() {
		for _, fd := range sources {
			unix.Close(fd)
		}
	}()
	for _, s := range m.Steps {
		if s.Kind == direct {
			if sources[s.Path], err = fence.Open(top(m.Shared, s.Path), s.Path); err != nil {
				delete(sources, s.Path)
				return nil, err
			}
		}
	}
	// It opens the real folders before something is put over them
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(program, "sandbox-keep", dir)
	cmd.Env, cmd.Dir, cmd.Stderr, cmd.SysProcAttr = clean, "/", os.Stderr, &syscall.SysProcAttr{Setsid: true}
	tell, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	heard, says, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = says
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	says.Close()
	ready := func() error {
		if n, _ := heard.Read(make([]byte, 1)); n != 1 {
			return errors.New("the projects can't be protected")
		}
		return nil
	}
	if err := ready(); err != nil {
		return nil, err
	}
	for _, p := range m.Shared {
		if err := errors.Join(unix.Mount(p, p, "", unix.MS_BIND|unix.MS_REC, ""), unix.Mount("", p, "", unix.MS_SHARED, "")); err != nil {
			return nil, fmt.Errorf("%s can't be mounted: %w", p, err)
		}
	}
	for _, s := range m.Steps {
		if err := m.step(dir, s, sources); err != nil {
			return nil, fmt.Errorf("%s can't be protected: %w", s.Path, err)
		}
	}
	unix.Unmount(filepath.Join(dir, "fences"), unix.MNT_DETACH) // They are where they belong now
	// From here on it looks after the files
	if _, err := tell.Write([]byte(".")); err != nil {
		return nil, err
	}
	return heard, ready()
}

func (m mounts) step(dir string, s step, sources map[string]int) error {
	if s.Kind == fixed {
		return m.fix(dir, s.Path)
	}
	at, err := fence.Open(top(m.Shared, s.Path), s.Path)
	if err != nil {
		return err
	}
	defer unix.Close(at)
	from := through(at)
	switch s.Kind {
	case behind:
		from = filepath.Join(dir, "fences", strconv.Itoa(s.Fence))
	case direct:
		from = through(sources[s.Path])
	}
	if err := unix.Mount(from, through(at), "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return err
	}
	// A copy of a shared mount belongs to it: what is mounted in one goes into the other too. Each has its own boxes only, which are made later
	now, err := fence.Open(top(m.Shared, s.Path), s.Path)
	if err != nil {
		return err
	}
	defer unix.Close(now)
	return cmp.Or(unix.Mount("", through(now), "", unix.MS_PRIVATE, ""), unix.Mount("", through(now), "", unix.MS_SHARED, ""))
}

// fix makes a file read-only, in all boxes at once. It is read-only before it gets there, because a change of the options stays in one box.
func (m mounts) fix(dir, p string) error {
	at, err := fence.Open(top(m.Shared, p), p)
	if err != nil {
		return err
	}
	defer unix.Close(at)
	var st unix.Stat_t
	var on unix.Statfs_t
	if err := cmp.Or(unix.Fstat(at, &st), unix.Fstatfs(at, &on)); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return errors.New("it isn't a file")
	}
	if on.Flags&unix.ST_RDONLY != 0 {
		return nil
	}
	again := filepath.Join(dir, "again")
	if err := unix.Mount(through(at), again, "", unix.MS_BIND, ""); err != nil {
		return err
	}
	defer unix.Unmount(again, unix.MNT_DETACH)
	if err := unix.Mount("", again, "", unix.MS_PRIVATE, ""); err != nil { // Or what happens to it would happen in the folder too
		return err
	}
	flags := uintptr(on.Flags) & (unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC | unix.MS_NOATIME | unix.MS_NODIRATIME)
	if on.Flags&unix.ST_RELATIME != 0 {
		flags |= unix.MS_RELATIME
	}
	if err := unix.Mount("", again, "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY|flags, ""); err != nil {
		return err
	}
	return unix.Mount(again, through(at), "", unix.MS_BIND, "")
}

// insideKeep answers for the fences, and protects files again that somebody outside replaced.
func insideKeep(dir string) error {
	in, err := load(filepath.Join(dir, "box.json"))
	if err != nil {
		return err
	}
	m := in.Mounts
	failed := make(chan error, 2)
	if len(m.Fences) > 0 {
		s, err := fence.Mount(filepath.Join(dir, "fences"), m.Fences)
		if err != nil {
			return err
		}
		go func() { failed <- s.Serve() }()
	}
	// Linux gives the number of a file that is gone to one that is made later, and Appeared would take that for the same one. It can't while the
	// file is open here. The fence does the same for its folders
	files := m.fixed()
	for _, p := range files {
		if _, err := fence.Open(top(m.Shared, p), p); err != nil {
			return fmt.Errorf("%s can't be protected: %w", p, err)
		}
	}
	// The rights of the person are enough for all but mounting. As the administrator that it is here, it could open what they closed
	const version, mounting = 0x20080522, 1 << unix.CAP_SYS_ADMIN
	header := unix.CapUserHeader{Version: version}
	sets := [2]unix.CapUserData{{Effective: mounting, Permitted: mounting}}
	if _, _, e := syscall.AllThreadsSyscall(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&sets[0])), 0); e != 0 {
		return fmt.Errorf("rights can't be given up: %w", e)
	}
	os.Stdout.WriteString(".")
	if n, _ := os.Stdin.Read(make([]byte, 1)); n != 1 {
		return errors.New("nobody waits for this")
	}
	watch, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		return err
	}
	names := map[int32][]string{}
	for _, p := range files {
		id, err := unix.InotifyAddWatch(watch, filepath.Dir(p), unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_ONLYDIR)
		if err != nil {
			return fmt.Errorf("%s can't be watched: %w", filepath.Dir(p), err)
		}
		names[int32(id)] = append(names[int32(id)], p)
	}
	again := func(list []string) {
		for _, p := range list {
			if err := m.fix(dir, p); err != nil && !errors.Is(err, unix.ENOENT) {
				fmt.Fprintf(os.Stderr, "%s isn't protected any more: %v\n", p, err)
			}
		}
	}
	again(files)
	os.Stdout.WriteString(".")
	go func() {
		events := make([]byte, 64*1024)
		for {
			n, err := unix.Read(watch, events)
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				failed <- err
				return
			}
			for e := events[:n]; len(e) >= unix.SizeofInotifyEvent; {
				id, mask, size := int32(binary.NativeEndian.Uint32(e)), binary.NativeEndian.Uint32(e[4:]), int(binary.NativeEndian.Uint32(e[12:]))
				name, _, _ := strings.Cut(string(e[16:16+size]), "\x00")
				e = e[16+size:]
				if mask&unix.IN_Q_OVERFLOW != 0 {
					again(files)
					continue
				}
				for _, p := range names[id] {
					if filepath.Base(p) == name {
						again([]string{p})
					}
				}
			}
		}
	}()
	return <-failed
}

// lost ends the program when what answers for the fences has ended.
func lost(keeper *os.File) {
	io.Copy(io.Discard, keeper)
	os.Exit(125)
}
