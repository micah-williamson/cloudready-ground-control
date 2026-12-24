package docker

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// part is one download. All of them are releases of the projects themselves.
type part struct {
	Address string
	Sum     string // sha256
	Size    int64
	Files   map[string]string // the name in it, and what it is called here. One without a name is the download itself
}

// set is what is fetched together. Its name changes with what is in it, so another version of Outpost never uses what this one fetched.
type set struct {
	parts  []part
	ending string
	about  string
}

func (s set) name() string {
	h := sha256.New()
	for _, p := range s.parts {
		io.WriteString(h, p.Sum)
	}
	return hex.EncodeToString(h.Sum(nil))[:16] + s.ending
}

func (s set) megabytes() int64 {
	n := int64(0)
	for _, p := range s.parts {
		n += p.Size
	}
	return n / 1e6
}

const (
	gvisor   = "https://storage.googleapis.com/gvisor/releases/release/20261221.0/"
	engine   = "https://download.docker.com/linux/static/stable/"
	buildx   = "https://github.com/docker/buildx/releases/download/v0.39.1/buildx-v0.39.1.linux-"
	buildkit = "https://github.com/moby/buildkit/releases/download/v0.35.2/buildkit-v0.35.2.linux-"
)

// To take newer ones: the checksums of gVisor are beside its files, those of buildx and BuildKit are on the pages of their releases. Docker gives none
// for its archives, so download them twice, from different networks.
var sets = map[string][2]set{
	"amd64": {{parts: []part{
		{gvisor + "x86_64/gvisor.tar.bz2", "e05d5b63a6625fe8305818deda245d67e86b4e6a449bb874c24856783c022fc1", 85751351, ofGvisor},
		{engine + "x86_64/docker-29.10.2.tgz", "6813af07af22b513006ef8c5a06ce9de8e19342274fdd300999ebd11ef5501d9", 78853339, ofEngine},
		{buildx + "amd64", "903090816da68f8bc1a2ff5346dd163a5adacfce4548d003c75df42cd47a9bf4", 68296864, map[string]string{"": "docker-buildx"}},
	}, about: "Docker for agents"}, {parts: []part{
		{buildkit + "amd64.tar.gz", "4c4f173e211d644cc02b04f6af5701d570888edcc28509e2b2835fa1cff49b67", 94665900, emulators("aarch64", "arm", "i386", "ppc64le", "riscv64", "s390x")},
	}, ending: "-platforms", about: "what emulates other platforms"}},
	"arm64": {{parts: []part{
		{gvisor + "aarch64/gvisor.tar.bz2", "024eec292495a599c876c4c3fc50d08b41302ad8672ef151203dd4f7ff94b5ce", 78651829, ofGvisor},
		{engine + "aarch64/docker-29.10.2.tgz", "99b00c61e432feedd1c723fb95c9d8b639e7d46948d527346764f467611d205f", 70818434, ofEngine},
		{buildx + "arm64", "05c88e0f9152825e609a1cdb391faf14d5f94d23d071eaecb87bae69d98da8b8", 63570080, map[string]string{"": "docker-buildx"}},
	}, about: "Docker for agents"}, {parts: []part{
		{buildkit + "arm64.tar.gz", "57def7822b3159b49843bcce41adde80f5622d0f28352acd5779a082b6ab9eb1", 87133942, emulators("x86_64", "arm", "i386", "ppc64le", "riscv64", "s390x")},
	}, ending: "-platforms", about: "what emulates other platforms"}},
}

var ofGvisor = map[string]string{"runsc": "runsc", "gvisor-bin/gvisor_sentry": "gvisor-bin/gvisor_sentry",
	"gvisor-bin/gvisor-sentry-prewarmer": "gvisor-bin/gvisor-sentry-prewarmer", "gvisor-bin/gvisor-proc-umounter": "gvisor-bin/gvisor-proc-umounter"}

var ofEngine = map[string]string{"docker/docker": "docker", "docker/dockerd": "dockerd", "docker/containerd": "containerd",
	"docker/containerd-shim-runc-v2": "containerd-shim-runc-v2", "docker/runc": "runc", "docker/docker-init": "docker-init"}

func emulators(names ...string) map[string]string {
	files := map[string]string{}
	for _, n := range names {
		files["bin/buildkit-qemu-"+n] = "buildkit-qemu-" + n
	}
	return files
}

// usual are the programs that every use needs, and others those for images of other platforms.
func usual() set  { return sets[runtime.GOARCH][0] }
func others() set { return sets[runtime.GOARCH][1] }

// Fetcher gets the programs into Folder when an agent needs them the first time. Agents can only read that folder, and only say that they need them:
// what is fetched is written down above.
type Fetcher struct {
	Folder string

	usual, others set // of a test
	client        *http.Client
	mu            sync.Mutex
	now           map[string]*getting
}

type getting struct {
	done chan struct{}
	err  error
	mu   sync.Mutex
	got  int64
}

const (
	wantUsual  = "usual"
	wantOthers = "others"
	patience   = 30 * time.Minute // for all of it
)

// Serve answers in the sandbox of an agent: a line with what it needs, and back come lines for people, and at last "ok" or why not.
func (f *Fetcher) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond) // Such as too many files
			continue
		}
		go f.answer(c)
	}
}

func (f *Fetcher) answer(c net.Conn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	want, err := bufio.NewReader(io.LimitReader(c, 20)).ReadString('\n')
	if err != nil {
		return
	}
	s := f.usual
	if s.parts == nil {
		s = usual()
	}
	switch strings.TrimSpace(want) {
	case wantUsual:
	case wantOthers:
		if s = f.others; s.parts == nil {
			s = others()
		}
	default:
		return
	}
	g := f.get(s)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	fmt.Fprintf(c, " Outpost downloads %s, once for this computer: %d MB\n", s.about, s.megabytes())
	for {
		select {
		case <-g.done:
			if g.err != nil {
				fmt.Fprintf(c, "-%s\n", strings.ReplaceAll(g.err.Error(), "\n", " "))
			} else {
				fmt.Fprintln(c, "ok")
			}
			return
		case <-tick.C:
			g.mu.Lock()
			got := g.got
			g.mu.Unlock()
			if _, err := fmt.Fprintf(c, " %d of %d MB\n", got/1e6, s.megabytes()); err != nil {
				return // The command ended. The download goes on, for the next one
			}
		}
	}
}

// Busy says whether something is being fetched, also when the agent that wanted it has ended.
func (f *Fetcher) Busy() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.now) > 0
}

// get fetches a set, once for all that ask for it at the same time.
func (f *Fetcher) get(s set) *getting {
	f.mu.Lock()
	defer f.mu.Unlock()
	if g := f.now[s.name()]; g != nil {
		return g
	}
	g := &getting{done: make(chan struct{})}
	if f.now == nil {
		f.now = map[string]*getting{}
	}
	f.now[s.name()] = g
	go func() {
		ctx, end := context.WithTimeout(context.Background(), patience)
		defer end()
		g.err = plainly(f.fetch(ctx, s, g), s)
		f.mu.Lock()
		delete(f.now, s.name()) // so it is tried again after an error
		f.mu.Unlock()
		close(g.done)
	}()
	return g
}

func (f *Fetcher) fetch(ctx context.Context, s set, g *getting) error {
	to := filepath.Join(f.Folder, s.name())
	if _, err := os.Stat(to); err == nil {
		return nil
	}
	if err := os.MkdirAll(f.Folder, 0o700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(f.Folder, unfinished)
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	ready := filepath.Join(work, "ready")
	for _, p := range s.parts {
		if err := f.part(ctx, p, filepath.Join(work, "download"), ready, g); err != nil {
			return fmt.Errorf("%s: %w", p.Address, err)
		}
	}
	return os.Rename(ready, to)
}

// plainly says what the person can do something about without the words of programs.
func plainly(err error, s set) error {
	var failed *url.Error
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return fmt.Errorf("the disk is full. It needs about %d MB while it is made ready", 2*s.megabytes())
	case errors.As(err, &failed):
		at := failed.URL
		if u, err := url.Parse(at); err == nil {
			at = u.Host
		}
		return fmt.Errorf("%s can't be reached from this computer: %w", at, failed.Err)
	}
	return err
}

// unfinished is how a folder is called until everything in it was checked.
const unfinished = ".unfinished-"

func (f *Fetcher) part(ctx context.Context, p part, file, to string, g *getting) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Address, nil)
	if err != nil {
		return err
	}
	client := f.client
	if client == nil {
		client = http.DefaultClient
	}
	answer, err := client.Do(r)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return errors.New(answer.Status)
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum, counter{g}), io.LimitReader(answer.Body, p.Size+1))
	if err != nil {
		return err
	}
	// Nothing in it is looked at before this
	if n != p.Size || hex.EncodeToString(sum.Sum(nil)) != p.Sum {
		return errors.New("it isn't the file that Outpost knows, so it wasn't used")
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return unpack(out, p, to)
}

type counter struct{ g *getting }

func (c counter) Write(data []byte) (int, error) {
	c.g.mu.Lock()
	c.g.got += int64(len(data))
	c.g.mu.Unlock()
	return len(data), nil
}

// unpack takes only the files that are named, each to its place.
func unpack(from io.Reader, p part, to string) error {
	write := func(name string, r io.Reader) error {
		at := filepath.Join(to, name)
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(at, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		return errors.Join(err, f.Close())
	}
	if name, whole := p.Files[""]; whole {
		return write(name, from)
	}
	var err error
	if strings.HasSuffix(p.Address, ".bz2") {
		from = bzip2.NewReader(bufio.NewReader(from))
	} else if from, err = gzip.NewReader(from); err != nil {
		return err
	}
	in, found := tar.NewReader(from), 0
	for {
		h, err := in.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if name := p.Files[path.Clean(h.Name)]; name != "" && h.Typeflag == tar.TypeReg {
			if err := write(name, in); err != nil {
				return err
			}
			found++
		}
	}
	if found != len(p.Files) {
		return errors.New("something is missing in it")
	}
	return nil
}
