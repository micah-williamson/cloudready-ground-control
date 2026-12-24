package fence

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// The messages between Linux and a file system in a program are in include/uapi/linux/fuse.h. Only what is needed here is written down.
const (
	opLookup = 1 + iota
	opForget
	opGetattr
	opSetattr
	opReadlink
	opSymlink
	_
	opMknod
	opMkdir
	opUnlink
	opRmdir
	opRename
	opLink
	opOpen
	opRead
	opWrite
	opStatfs
	opRelease
	_
	opFsync
	opSetxattr
	opGetxattr
	opListxattr
	opRemovexattr
	opFlush
	opInit
	opOpendir
	opReaddir
	opReleasedir
	opFsyncdir
)

const (
	opCreate      = 35
	opInterrupt   = 36
	opDestroy     = 38
	opBatchForget = 42
	opRename2     = 45

	head     = 40         // of each message
	mostData = 128 * 1024 // in one message
	rootID   = 1
	workers  = 6
)

// node is a file or folder that Linux knows by its number. A folder is held open. A file is found by its name in its folder, and has to be
// the same one as before.
type node struct {
	id      uint64
	is      identity
	parent  *node // nil for the folders that are shown, and for the one that has them
	name    string
	fd      int // of a folder, or -1
	lookups uint64
	used    int   // by the nodes in it
	opened  []int // files that are open now. Such a file can be under another name, or under none
}

type identity struct {
	dev, ino uint64
	kind     uint32
	names    *names
	kept     bool // it is one of the names, or in one: nothing can change
}

// Server is a fence that is mounted.
type Server struct {
	device int
	tops   []*node
	mu     sync.RWMutex // for all below, and for what nodes and names have in them
	nodes  map[uint64]*node
	known  map[identity]*node
	last   uint64

	files  sync.Mutex // for the two below, and node.opened
	open   map[uint64]handle
	handle uint64
}

type handle struct {
	fd   int
	node *node
}

// Mount shows the folders in the folder `at`, by their number: the first is at + "/0". It needs the right to mount there. The real folders
// are opened here, so something can be mounted over them afterwards. Nothing in `at` answers before Serve.
func Mount(at string, folders []Folder) (*Server, error) {
	s := &Server{nodes: map[uint64]*node{}, known: map[identity]*node{}, last: rootID, open: map[uint64]handle{}}
	s.nodes[rootID] = &node{id: rootID, fd: -1, lookups: 1}
	for _, f := range folders {
		fd, err := Open("/", f.Path)
		if err != nil {
			return nil, err
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return nil, err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return nil, fmt.Errorf("%s isn't a folder", f.Path)
		}
		s.last++
		n := &node{id: s.last, fd: fd, lookups: 1, is: identity{dev: st.Dev, ino: st.Ino, kind: unix.S_IFDIR, names: newNames(f.Keep)}}
		s.nodes[n.id], s.known[n.is] = n, n
		s.tops = append(s.tops, n)
	}
	var err error
	if s.device, err = unix.Open("/dev/fuse", unix.O_RDWR|unix.O_CLOEXEC, 0); err != nil {
		return nil, fmt.Errorf("/dev/fuse can't be opened: %w", err)
	}
	options := fmt.Sprintf("fd=%d,rootmode=40000,user_id=%d,group_id=%d,default_permissions,max_read=%d", s.device, os.Getuid(), os.Getgid(), mostData)
	if err := unix.Mount("cloudready-outpost", at, "fuse", unix.MS_NOSUID|unix.MS_NODEV, options); err != nil {
		return nil, fmt.Errorf("the Git folders can't be protected: %w", err)
	}
	return s, nil
}

// Open gives a folder or file below `top` without following any link, only to refer to it.
func Open(top, path string) (int, error) {
	rel, err := filepath.Rel(top, path)
	if err != nil || !filepath.IsLocal(rel) {
		return -1, fmt.Errorf("%s isn't in %s", path, top)
	}
	const how = unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open(top, how, 0)
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: top, Err: err}
	}
	for part := range strings.SplitSeq(rel, "/") {
		if part == "." {
			continue
		}
		next, err := unix.Openat(fd, part, how, 0)
		unix.Close(fd)
		if err != nil {
			return -1, &os.PathError{Op: "open", Path: path, Err: err}
		}
		fd = next
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT == unix.S_IFLNK {
		unix.Close(fd)
		return -1, fmt.Errorf("%s is a link", path)
	}
	return fd, nil
}

// Serve answers until the fence is unmounted everywhere.
func (s *Server) Serve() error {
	unix.Umask(0) // Linux has applied the one of the program already
	failed := make(chan error, workers)
	for range workers {
		go func() { failed <- s.work() }()
	}
	return <-failed
}

func (s *Server) work() error {
	in, out := make([]byte, mostData+4096), make([]byte, 16+mostData)
	for {
		n, err := unix.Read(s.device, in)
		switch {
		case err == unix.EINTR || err == unix.EAGAIN || err == unix.ENOENT: // The last one is a message that was taken back
			continue
		case err == unix.ENODEV:
			return nil
		case err != nil:
			return err
		case n < head:
			return errors.New("a message without a beginning")
		}
		m := message{op: binary.NativeEndian.Uint32(in[4:]), node: binary.NativeEndian.Uint64(in[16:]), in: in[head:n], out: out[16:16]}
		answers, err := s.answer(&m)
		if !answers {
			continue
		}
		var e syscall.Errno
		if err != nil {
			m.out = m.out[:0]
			if !errors.As(err, &e) {
				e = unix.EIO
			}
		}
		size := 16 + len(m.out)
		binary.NativeEndian.PutUint32(out, uint32(size))
		binary.NativeEndian.PutUint32(out[4:], uint32(-int32(e)))
		copy(out[8:16], in[8:16])
		if _, err := unix.Write(s.device, out[:size]); err == unix.ENODEV {
			return nil
		}
	}
}

type message struct {
	op   uint32
	node uint64
	in   []byte
	out  []byte // has room for mostData
}

func (m *message) u32(at int) uint32 { return binary.NativeEndian.Uint32(m.in[at:]) }
func (m *message) u64(at int) uint64 { return binary.NativeEndian.Uint64(m.in[at:]) }
func (m *message) put32(list ...uint32) {
	for _, v := range list {
		m.out = binary.NativeEndian.AppendUint32(m.out, v)
	}
}
func (m *message) put64(list ...uint64) {
	for _, v := range list {
		m.out = binary.NativeEndian.AppendUint64(m.out, v)
	}
}

// text gives the names from a place on. Linux never sends one with a slash, but this is what everything depends on.
func (m *message) text(at, count int) ([]string, error) {
	list := strings.SplitN(string(m.in[at:]), "\x00", count+1)
	if len(list) <= count {
		return nil, unix.EINVAL
	}
	for i, name := range list[:count] {
		if m.op == opSymlink && i == 1 {
			continue // Where a link leads. Nobody follows it here
		}
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			return nil, unix.EINVAL
		}
	}
	return list[:count], nil
}

// needs is how long a message has to be at least, before the names in it.
var needs = map[uint32]int{opForget: 8, opGetattr: 16, opSetattr: 88, opMknod: 16, opMkdir: 8, opRename: 8, opRename2: 16, opLink: 8, opOpen: 8, opRead: 40, opWrite: 40,
	opRelease: 24, opFsync: 16, opInit: 16, opOpendir: 8, opReaddir: 40, opReleasedir: 24, opFsyncdir: 16, opCreate: 16, opBatchForget: 8}

func (s *Server) answer(m *message) (answers bool, err error) {
	if len(m.in) < needs[m.op] {
		return m.op != opForget && m.op != opBatchForget, unix.EINVAL
	}
	switch m.op {
	case opInit:
		return true, s.begin(m)
	case opForget:
		s.forget(m.node, m.u64(0))
		return false, nil
	case opBatchForget:
		for i := 8; i+16 <= len(m.in); i += 16 {
			s.forget(m.u64(i), m.u64(i+8))
		}
		return false, nil
	case opLookup:
		names, err := m.text(0, 1)
		if err != nil {
			return true, err
		}
		return true, s.lookup(m, names[0])
	case opCreate:
		return true, s.create(m)
	case opSymlink, opMknod, opMkdir, opLink:
		name, err := s.add(m)
		if err != nil {
			return true, err
		}
		return true, s.lookup(m, name)
	case opUnlink, opRmdir:
		return true, s.remove(m)
	case opRename, opRename2:
		return true, s.rename(m)
	case opRead, opWrite, opRelease, opReleasedir, opFsync, opFsyncdir, opReaddir:
		return true, s.file(m)
	case opFlush, opDestroy:
		return true, nil
	case opInterrupt:
		return true, unix.ENOSYS // Nothing here waits for long
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := s.nodes[m.node]
	if n == nil {
		return true, unix.ESTALE
	}
	switch m.op {
	case opGetattr:
		return true, s.attributes(m, n)
	case opSetattr:
		return true, s.change(m, n)
	case opReadlink:
		dir, name, err := n.at()
		if err != nil {
			return true, err
		}
		size, err := unix.Readlinkat(dir, name, m.out[:4096])
		if err == nil {
			m.out = m.out[:size]
		}
		return true, err
	case opOpen, opOpendir:
		fd, err := n.open(int(m.u32(0)))
		if err != nil {
			return true, err
		}
		m.put64(s.hold(fd, n))
		m.put32(0, 0)
		return true, nil
	case opStatfs:
		var st unix.Statfs_t
		fd := n.fd
		if fd < 0 {
			fd = s.tops[0].fd
			if n.parent != nil {
				fd = n.parent.fd
			}
		}
		if err := unix.Fstatfs(fd, &st); err != nil {
			return true, err
		}
		m.put64(st.Blocks, st.Bfree, st.Bavail, st.Files, st.Ffree)
		m.put32(uint32(st.Bsize), uint32(st.Namelen), uint32(st.Frsize), 0, 0, 0, 0, 0, 0, 0)
		return true, nil
	}
	return true, unix.ENOSYS // Linux does without it then
}

func (s *Server) begin(m *message) error {
	const version, minor = 7, 31
	if m.u32(0) != version || m.u32(4) < 23 {
		return unix.EPROTO
	}
	// Several reads at once, more than a page in a write, no old content after a change from outside, and several names of a folder at once
	const asyncRead, bigWrites, autoInvalidate, parallel = 1 << 0, 1 << 5, 1 << 12, 1 << 18
	m.put32(version, min(minor, m.u32(4)), m.u32(8), m.u32(12)&(asyncRead|bigWrites|autoInvalidate|parallel))
	m.put32(12|9<<16, mostData, 1) // at most 12 in the background, and how exact times are
	m.put32(0, 0, 0, 0, 0, 0, 0, 0, 0)
	return nil
}

// at is where a node is, for calls that take a folder and a name.
func (n *node) at() (dir int, name string, err error) {
	if n.fd >= 0 {
		return n.fd, "", nil
	}
	if n.parent == nil {
		return -1, "", unix.EPERM
	}
	return n.parent.fd, n.name, nil
}

// stat also says whether it is still the same file. If not, Linux looks for it again.
func (s *Server) stat(n *node) (st unix.Stat_t, err error) {
	dir, name, err := n.at()
	if err != nil {
		return st, err
	}
	if err = unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW|unix.AT_EMPTY_PATH); err == nil && n.same(st) {
		return st, nil
	}
	s.files.Lock()
	defer s.files.Unlock()
	if len(n.opened) > 0 {
		return st, unix.Fstat(n.opened[0], &st)
	}
	return st, unix.ESTALE
}

func (n *node) same(st unix.Stat_t) bool {
	return st.Dev == n.is.dev && st.Ino == n.is.ino && st.Mode&unix.S_IFMT == n.is.kind
}

// refuses says that a name in this folder has to stay as it is, or that it is a folder on the way to such a name.
func (n *node) refuses(name string) bool {
	return n.fd < 0 || n.is.kept || n.is.names.keeps(name) || n.is.names.on(name) != nil
}

// get opens exactly this file, and never what somebody put in its place.
func (n *node) get(flags int) (int, error) {
	dir, name, err := n.at()
	if err != nil {
		return -1, err
	}
	if n.fd >= 0 {
		name = "."
	}
	fd, err := unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err == unix.ENOENT && n.fd < 0 {
		return -1, unix.ESTALE // It can have another name by now. Linux looks for it again
	}
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || !n.same(st) {
		unix.Close(fd)
		return -1, unix.ESTALE
	}
	return fd, nil
}

func (n *node) open(flags int) (int, error) {
	switch {
	case n.is.kind == unix.S_IFDIR:
		return n.get(unix.O_RDONLY | unix.O_DIRECTORY)
	case n.is.kind != unix.S_IFREG:
		return -1, unix.ENXIO // Linux does it itself for all others
	case n.is.kept && (flags&unix.O_ACCMODE != unix.O_RDONLY || flags&unix.O_TRUNC != 0):
		return -1, unix.EROFS
	}
	return n.get(flags & (unix.O_ACCMODE | unix.O_APPEND | unix.O_SYNC | unix.O_DSYNC))
}

func (s *Server) hold(fd int, n *node) uint64 {
	s.files.Lock()
	defer s.files.Unlock()
	s.handle++
	s.open[s.handle] = handle{fd, n}
	n.opened = append(n.opened, fd)
	return s.handle
}

// lookup answers with what a name is. Linux asks each time, because all can change from outside.
func (s *Server) lookup(m *message, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent := s.nodes[m.node]
	if parent == nil {
		return unix.ESTALE
	}
	if parent.id == rootID {
		i, err := strconv.Atoi(name)
		if err != nil || i < 0 || i >= len(s.tops) {
			return unix.ENOENT
		}
		return s.entry(m, s.tops[i])
	}
	if parent.fd < 0 {
		return unix.ENOTDIR
	}
	var st unix.Stat_t
	if err := unix.Fstatat(parent.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	is := identity{dev: st.Dev, ino: st.Ino, kind: st.Mode & unix.S_IFMT, kept: parent.is.kept || parent.is.names.keeps(name)}
	if is.kind == unix.S_IFDIR && !is.kept {
		parent.is.names.seen(name, st.Ino)
		is.names = parent.is.names.on(name)
	}
	n := s.known[is]
	if n == nil {
		n = &node{is: is, fd: -1}
		if is.kind == unix.S_IFDIR {
			fd, err := unix.Openat(parent.fd, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			var now unix.Stat_t
			if err := unix.Fstat(fd, &now); err != nil || !n.same(now) {
				unix.Close(fd)
				return unix.ESTALE
			}
			n.fd = fd
		}
		s.last++
		n.id = s.last
		s.nodes[n.id], s.known[is] = n, n
	}
	if n.fd < 0 && (n.parent != parent || n.name != name) {
		before := n.parent
		n.parent, n.name = parent, name
		parent.used++
		s.unused(before)
	}
	return s.entry(m, n)
}

// entry writes down a node that Linux knows from now on.
func (s *Server) entry(m *message, n *node) error {
	st, err := s.stat(n)
	if err != nil {
		if n.lookups == 0 {
			s.release(n)
		}
		return err
	}
	n.lookups++
	m.put64(n.id, 0, 0, 0, 0)
	m.attributes(st)
	return nil
}

// unused is for the folder of a node that is gone or elsewhere.
func (s *Server) unused(n *node) {
	if n != nil {
		n.used--
		s.release(n)
	}
}

func (s *Server) release(n *node) {
	if n.lookups > 0 || n.used > 0 || s.nodes[n.id] != n {
		return
	}
	delete(s.nodes, n.id)
	delete(s.known, n.is)
	if n.fd >= 0 {
		unix.Close(n.fd)
	}
	s.unused(n.parent)
}

func (s *Server) forget(id, times uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.nodes[id]; n != nil && id != rootID {
		n.lookups -= min(times, n.lookups)
		s.release(n)
	}
}

func (m *message) attributes(st unix.Stat_t) {
	m.put64(st.Ino, uint64(st.Size), uint64(st.Blocks), uint64(st.Atim.Sec), uint64(st.Mtim.Sec), uint64(st.Ctim.Sec))
	m.put32(uint32(st.Atim.Nsec), uint32(st.Mtim.Nsec), uint32(st.Ctim.Nsec), st.Mode, uint32(st.Nlink), st.Uid, st.Gid, uint32(st.Rdev), uint32(st.Blksize), 0)
}

func (s *Server) attributes(m *message, n *node) (err error) {
	var st unix.Stat_t
	const byHandle = 1
	switch {
	case n.id == rootID:
		st.Mode, st.Nlink, st.Ino, st.Uid, st.Gid = unix.S_IFDIR|0o555, 2, 1, uint32(os.Getuid()), uint32(os.Getgid())
	case m.op == opGetattr && m.u32(0)&byHandle != 0:
		s.files.Lock()
		h, ok := s.open[m.u64(8)]
		s.files.Unlock()
		if !ok {
			return unix.EBADF
		}
		err = unix.Fstat(h.fd, &st)
	default:
		st, err = s.stat(n)
	}
	if err != nil {
		return err
	}
	m.put64(0, 0)
	m.attributes(st)
	return nil
}

func (s *Server) change(m *message, n *node) error {
	const mode, uid, gid, size, atime, mtime, byHandle, atimeNow, mtimeNow = 1, 2, 4, 8, 16, 32, 64, 128, 256
	if n.is.kept || n.id == rootID {
		return unix.EROFS
	}
	what := m.u32(0)
	if what&size != 0 {
		fd := -1
		if what&byHandle != 0 {
			s.files.Lock()
			if h, ok := s.open[m.u64(8)]; ok {
				fd, _ = unix.FcntlInt(uintptr(h.fd), unix.F_DUPFD_CLOEXEC, 0)
			}
			s.files.Unlock()
		} else {
			var err error
			if fd, err = n.open(unix.O_WRONLY); err != nil {
				return err
			}
		}
		if fd < 0 {
			return unix.EBADF
		}
		err := unix.Ftruncate(fd, int64(m.u64(16)))
		unix.Close(fd)
		if err != nil {
			return err
		}
	}
	if what&(mode|uid|gid|atime|mtime) != 0 {
		// A name would be followed when somebody makes it a link in this moment. This is the file itself
		fd, err := n.get(unix.O_PATH)
		if err != nil { // One that is open can be under another name, or under none
			s.files.Lock()
			if len(n.opened) > 0 {
				fd, err = unix.FcntlInt(uintptr(n.opened[0]), unix.F_DUPFD_CLOEXEC, 0)
			}
			s.files.Unlock()
		}
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		p := "/proc/self/fd/" + strconv.Itoa(fd)
		if what&(uid|gid) != 0 {
			owner, group := -1, -1
			if what&uid != 0 {
				owner = int(m.u32(76))
			}
			if what&gid != 0 {
				group = int(m.u32(80))
			}
			if err := unix.Chown(p, owner, group); err != nil {
				return err
			}
		}
		if what&mode != 0 {
			if err := unix.Chmod(p, m.u32(68)&0o7777); err != nil {
				return err
			}
		}
		if what&(atime|mtime) != 0 {
			times := []unix.Timespec{{Nsec: unix.UTIME_OMIT}, {Nsec: unix.UTIME_OMIT}}
			for i, bit := range [][2]uint32{{atime, atimeNow}, {mtime, mtimeNow}} {
				if what&bit[1] != 0 {
					times[i].Nsec = unix.UTIME_NOW
				} else if what&bit[0] != 0 {
					times[i] = unix.NsecToTimespec(int64(m.u64(32+8*i))*1e9 + int64(m.u32(56+4*i)))
				}
			}
			if err := unix.UtimesNanoAt(unix.AT_FDCWD, p, times, 0); err != nil {
				return err
			}
		}
	}
	return s.attributes(m, n)
}

// add makes something that isn't a file with content.
func (s *Server) add(m *message) (name string, err error) {
	at, count := needs[m.op], 1
	if m.op == opSymlink {
		count = 2
	}
	texts, err := m.text(at, count)
	if err != nil {
		return "", err
	}
	name = texts[0]
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.nodes[m.node]
	if dir == nil {
		return "", unix.ESTALE
	}
	// A folder on the way to a name can be made when it isn't there, such as the first of "worktrees"
	if dir.refuses(name) && (m.op != opMkdir || dir.fd < 0 || dir.is.kept || dir.is.names.keeps(name)) {
		return "", unix.EROFS
	}
	switch m.op {
	case opSymlink:
		err = unix.Symlinkat(texts[1], dir.fd, name)
	case opMkdir:
		if err = unix.Mkdirat(dir.fd, name, m.u32(0)&0o7777); err == nil {
			var st unix.Stat_t
			if err = unix.Fstatat(dir.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
				dir.is.names.made(name, st.Ino)
			}
		}
	case opMknod:
		if kind := m.u32(0) & unix.S_IFMT; kind != unix.S_IFREG && kind != unix.S_IFIFO && kind != unix.S_IFSOCK {
			return "", unix.EPERM
		}
		err = unix.Mknodat(dir.fd, name, m.u32(0), 0)
	case opLink:
		from := s.nodes[m.u64(0)]
		if from == nil || from.fd >= 0 {
			return "", unix.EPERM
		}
		if from.is.kept {
			return "", unix.EROFS
		}
		old, was, err := from.at()
		if err != nil {
			return "", err
		}
		return name, unix.Linkat(old, was, dir.fd, name, 0)
	}
	return name, err
}

func (s *Server) remove(m *message) error {
	names, err := m.text(0, 1)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.nodes[m.node]
	if dir == nil {
		return unix.ESTALE
	}
	if dir.refuses(names[0]) {
		return unix.EROFS
	}
	if m.op == opUnlink {
		return unix.Unlinkat(dir.fd, names[0], 0)
	}
	if err = unix.Unlinkat(dir.fd, names[0], unix.AT_REMOVEDIR); err == nil {
		dir.is.names.gone(names[0])
	}
	return err
}

func (s *Server) rename(m *message) error {
	names, err := m.text(needs[m.op], 2)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	from, to := s.nodes[m.node], s.nodes[m.u64(0)]
	if from == nil || to == nil {
		return unix.ESTALE
	}
	flags := uint32(0)
	if m.op == opRename2 {
		if flags = m.u32(8); flags&^(unix.RENAME_NOREPLACE|unix.RENAME_EXCHANGE) != 0 {
			return unix.EINVAL
		}
	}
	if from.refuses(names[0]) || to.refuses(names[1]) {
		return unix.EROFS
	}
	if flags == 0 {
		err = unix.Renameat(from.fd, names[0], to.fd, names[1])
	} else {
		err = unix.Renameat2(from.fd, names[0], to.fd, names[1], uint(flags))
	}
	if err == nil && flags&unix.RENAME_EXCHANGE == 0 {
		from.is.names.gone(names[0])
	}
	return err
}

func (s *Server) create(m *message) error {
	names, err := m.text(16, 1)
	if err != nil {
		return err
	}
	name := names[0]
	s.mu.RLock()
	dir := s.nodes[m.node]
	if dir == nil || dir.refuses(name) {
		s.mu.RUnlock()
		if dir == nil {
			return unix.ESTALE
		}
		return unix.EROFS
	}
	flags := int(m.u32(0))&(unix.O_ACCMODE|unix.O_APPEND|unix.O_SYNC|unix.O_DSYNC|unix.O_EXCL|unix.O_TRUNC) | unix.O_CREAT | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	fd, err := unix.Openat(dir.fd, name, flags, m.u32(4)&0o7777)
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	if err := s.lookup(m, name); err != nil {
		unix.Close(fd)
		return err
	}
	id := binary.NativeEndian.Uint64(m.out)
	s.mu.RLock()
	n := s.nodes[id]
	s.mu.RUnlock()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || n == nil || !n.same(st) || n.is.kind != unix.S_IFREG {
		unix.Close(fd)
		s.forget(id, 1)
		return unix.ESTALE
	}
	m.put64(s.hold(fd, n))
	m.put32(0, 0)
	return nil
}

// file is for what is open already.
func (s *Server) file(m *message) error {
	id := m.u64(0)
	s.files.Lock()
	h, ok := s.open[id]
	if ok && (m.op == opRelease || m.op == opReleasedir) {
		delete(s.open, id)
		for i, fd := range h.node.opened {
			if fd == h.fd {
				h.node.opened = append(h.node.opened[:i], h.node.opened[i+1:]...)
				break
			}
		}
	}
	s.files.Unlock()
	if !ok {
		return unix.EBADF
	}
	switch m.op {
	case opRelease, opReleasedir:
		unix.Close(h.fd)
	case opFsync, opFsyncdir:
		if m.u32(8)&1 != 0 {
			return unix.Fdatasync(h.fd)
		}
		return unix.Fsync(h.fd)
	case opRead:
		size, err := unix.Pread(h.fd, m.out[:min(m.u32(16), mostData)], int64(m.u64(8)))
		if err != nil {
			return err
		}
		m.out = m.out[:size]
	case opWrite:
		data := m.in[40:]
		if uint32(len(data)) != m.u32(16) {
			return unix.EINVAL
		}
		size, err := unix.Pwrite(h.fd, data, int64(m.u64(8)))
		if err != nil {
			return err
		}
		m.put32(uint32(size), 0)
	case opReaddir:
		return m.list(h.fd)
	}
	return nil
}

// list gives the names in a folder, from a place on that was given before.
func (m *message) list(fd int) error {
	if _, err := unix.Seek(fd, int64(m.u64(8)), unix.SEEK_SET); err != nil {
		return err
	}
	room := int(min(m.u32(16), mostData))
	entries := make([]byte, 32*1024)
	for {
		n, err := unix.Getdents(fd, entries)
		if err != nil || n == 0 {
			return err
		}
		for e := entries[:n]; len(e) > 0; e = e[binary.NativeEndian.Uint16(e[16:]):] {
			name, _, _ := strings.Cut(string(e[19:binary.NativeEndian.Uint16(e[16:])]), "\x00")
			size := (24 + len(name) + 7) &^ 7
			if len(m.out)+size > room {
				return nil
			}
			m.put64(binary.NativeEndian.Uint64(e), binary.NativeEndian.Uint64(e[8:]))
			m.put32(uint32(len(name)), uint32(e[18]))
			m.out = append(m.out, name...)
			m.out = append(m.out, make([]byte, size-24-len(name))...)
		}
	}
}
