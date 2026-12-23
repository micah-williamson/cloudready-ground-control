// Package hub is a place for repositories that wants a login, for tests, as GitHub is. It only answers on this computer.
package hub

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const user, password = "sam", "pw"

type Hub struct {
	t       *testing.T
	Folder  string // with the repositories
	Address string // without a login
}

// Git runs git in a folder, for the test itself.
func Git(t *testing.T, folder string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = folder
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

// New has one repository, shop.git. The login for it is in ~/.git-credentials, so HOME has to be one of the test.
func New(t *testing.T) *Hub {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't here")
	}
	where, err := exec.Command("git", "--exec-path").Output()
	backend := filepath.Join(strings.TrimSpace(string(where)), "git-http-backend")
	if runtime.GOOS == "windows" {
		backend += ".exe"
	}
	if _, missing := os.Stat(backend); err != nil || missing != nil {
		t.Skip("git-http-backend isn't here")
	}
	h := &Hub{t: t, Folder: t.TempDir()}
	Git(t, h.Folder, "init", "-q", "--bare", "shop.git")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != user || p != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		(&cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + h.Folder, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + user}}).ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	h.Address = server.URL + "/shop.git"
	home := os.Getenv("HOME")
	write(t, filepath.Join(home, ".git-credentials"), h.WithLogin("")+"\n")
	// The empty one takes out those of the system. On a Mac that is the Keychain, which waits for a dialog in a new home folder
	write(t, filepath.Join(home, ".gitconfig"), "[safe]\n\tdirectory = *\n[credential]\n\thelper =\n\thelper = store\n[user]\n\tname = T\n\temail = t@example.com\n")
	return h
}

// WithLogin is the address with the login in it.
func (h *Hub) WithLogin(repository string) string {
	return strings.Replace(strings.TrimSuffix(h.Address, "/shop.git"), "://", "://"+user+":"+password+"@", 1) + repository
}

// Project makes a folder with a branch "main" that is on the remote, and one commit more on "feature", which isn't.
func (h *Hub) Project(folder string) {
	h.t.Helper()
	write(h.t, filepath.Join(folder, "README.md"), "A shop\n")
	Git(h.t, folder, "init", "-q")
	Git(h.t, folder, "add", ".")
	Git(h.t, folder, "commit", "-qm", "first")
	Git(h.t, folder, "push", "-q", filepath.Join(h.Folder, "shop.git"), "main")
	Git(h.t, folder, "remote", "add", "origin", h.Address)
	Git(h.t, folder, "commit", "-q", "--allow-empty", "-m", "second")
	Git(h.t, folder, "switch", "-qc", "feature")
	Git(h.t, folder, "commit", "-q", "--allow-empty", "-m", "third")
}

// Has says which branches are there, each with the last commit, such as "feature:third main:first".
func (h *Hub) Has() string {
	h.t.Helper()
	return strings.Join(strings.Split(Git(h.t, filepath.Join(h.Folder, "shop.git"), "for-each-ref", "--format=%(refname:short):%(contents:subject)", "refs/heads"), "\n"), " ")
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
