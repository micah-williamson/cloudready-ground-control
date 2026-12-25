package docker

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func packed(t *testing.T, files map[string]string) []byte {
	t.Helper()
	b := &bytes.Buffer{}
	z := gzip.NewWriter(b)
	w := tar.NewWriter(z)
	for name, text := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o777, Size: int64(len(text))}); err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(text))
	}
	w.Close()
	z.Close()
	return b.Bytes()
}

// wants asks as the command does, and gives the last line.
func wants(t *testing.T, f *Fetcher, what string) string {
	t.Helper()
	at := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go f.Serve(l)
	c, err := net.Dial("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	c.Write([]byte(what + "\n"))
	last := ""
	for lines := bufio.NewScanner(c); lines.Scan(); {
		last = lines.Text()
	}
	return last
}

func TestFetch(t *testing.T) {
	if runtime.GOOS == "windows" { // where it once got no answer for ten minutes
		t.Skip("agents have no Docker on Windows yet, so nothing asks for its programs there")
	}
	data := packed(t, map[string]string{"a/program": "one", "../../evil": "two", "a/other": "three"})
	sum := sha256.Sum256(data)
	var asked atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		time.Sleep(100 * time.Millisecond)
		if r.URL.Path == "/gone" {
			w.WriteHeader(404)
			return
		}
		w.Write(data)
	}))
	defer site.Close()
	good := part{site.URL + "/x.tgz", hex.EncodeToString(sum[:]), int64(len(data)), map[string]string{"a/program": "sub/program"}}
	for why, change := range map[string]func(*part){
		"":                                 func(*part) {},
		"it isn't the file":                func(p *part) { p.Sum = strings.Repeat("0", 64) },
		"isn't the file that Outpost know": func(p *part) { p.Size-- },
		"404":                              func(p *part) { p.Address = site.URL + "/gone" },
		"127.0.0.1:1 can't be reached from this computer": func(p *part) { p.Address = "http://127.0.0.1:1/x.tgz" },
		"something is missing in it":                      func(p *part) { p.Files = map[string]string{"a/program": "x", "a/none": "y"} },
	} {
		p := good
		change(&p)
		f := &Fetcher{Folder: filepath.Join(t.TempDir(), "programs"), usual: set{parts: []part{p}, about: "it"}}
		got := wants(t, f, wantUsual)
		there, _ := filepath.Glob(f.Folder + "/*")
		hidden, _ := filepath.Glob(f.Folder + "/.*")
		if why != "" {
			if !strings.HasPrefix(got, "-") || !strings.Contains(got, why) || len(there)+len(hidden) > 0 {
				t.Errorf("%s: %q %v %v", why, got, there, hidden)
			}
			continue
		}
		content, _ := os.ReadFile(filepath.Join(f.Folder, f.usual.name(), "sub/program"))
		all, _ := filepath.Glob(filepath.Join(f.Folder, f.usual.name(), "*"))
		if got != "ok" || string(content) != "one" || len(all) != 1 || len(there) != 1 || len(hidden) > 0 {
			t.Errorf("%q %q %v %v %v", got, content, all, there, hidden)
		}
		// It isn't fetched again, also not for two at the same time
		os.RemoveAll(f.Folder)
		asked.Store(0)
		second := make(chan string)
		go func() { second <- wants(t, f, wantUsual) }()
		if a, b := wants(t, f, wantUsual), <-second; a != "ok" || b != "ok" || asked.Load() != 1 {
			t.Error(a, b, asked.Load())
		}
		if wants(t, f, wantUsual) != "ok" || asked.Load() != 1 || f.Busy() {
			t.Error("it was fetched again", asked.Load())
		}
	}
	// Commands can't name anything else
	if got := wants(t, &Fetcher{Folder: t.TempDir()}, "http://evil.example"); got != "" {
		t.Error(got)
	}
}

func TestWithoutSpace(t *testing.T) {
	err := plainly(fmt.Errorf("https://r.example/x: %w", &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}), set{parts: []part{{Size: 100e6}}})
	if err.Error() != "the disk is full. It needs about 200 MB while it is made ready" {
		t.Error(err)
	}
}

// Every set has all that the others have, and an address of a certain version.
func TestSets(t *testing.T) {
	for arch, both := range sets {
		if both[0].name() == both[1].name() || len(both[0].parts) != 3 || len(both[1].parts) != 1 {
			t.Error(arch)
		}
		for _, s := range both {
			for _, p := range s.parts {
				if len(p.Sum) != 64 || p.Size < 1e6 || !strings.HasPrefix(p.Address, "https://") || strings.Contains(p.Address, "latest") || len(p.Files) == 0 {
					t.Error(arch, p.Address)
				}
			}
		}
	}
}
