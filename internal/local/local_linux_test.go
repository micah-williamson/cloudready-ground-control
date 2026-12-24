package local

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

func build(t *testing.T, to, what string) {
	t.Helper()
	command := exec.Command("go", "build", "-o", to, what)
	command.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// An agent in the real sandbox can't open the window, with its own program as little as with ours. OUTPOST_TEST_HELPER and OUTPOST_TEST_REQUIRE are as in
// internal/sandbox.
func TestAnAgentCannotOpenTheWindow(t *testing.T) {
	home, err := os.MkdirTemp("", "op") // t.TempDir can be too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	settings, shop := filepath.Join(home, ".config/cloudready-outpost"), filepath.Join(home, "dev/shop")
	for _, folder := range []string{settings, shop} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	helper := os.Getenv("OUTPOST_TEST_HELPER")
	if helper == "" {
		helper = home + "/helper"
		build(t, helper, "../sandbox/testdata/helper")
	}
	build(t, shop+"/outpost", "../../cmd/outpost")
	var lacks strings.Builder
	problems := exec.Command(helper, "problems")
	problems.Stderr = &lacks
	if err := problems.Run(); err != nil || lacks.Len() > 0 {
		if os.Getenv("OUTPOST_TEST_REQUIRE") != "" {
			t.Fatal("no sandbox here: ", err, lacks.String())
		}
		t.Skip("no sandbox here: ", err, lacks.String())
	}
	t.Setenv("HOME", home)
	for _, one := range []string{"XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "OUTPOST_HOME"} {
		t.Setenv(one, "")
	}
	os.WriteFile(settings+"/settings.json", []byte(`{}`), 0o600)
	var opened atomic.Int32
	socket := settings + "/socket"
	if err := Serve(t.Context(), socket, Running{Front: func(string) error { opened.Add(1); return nil }}); err != nil {
		t.Fatal(err)
	}
	asks := shop + "/open.py"
	os.WriteFile(asks, []byte(`import socket, sys
s = socket.socket(socket.AF_UNIX); s.settimeout(5); s.connect(sys.argv[1])
s.sendall(b'{"do":"front"}'); s.shutdown(socket.SHUT_WR); sys.exit(s.recv(99) == b"")`), 0o644)
	if out, err := exec.Command("python3", asks, socket).CombinedOutput(); err != nil || opened.Swap(0) != 1 {
		t.Fatalf("this test wouldn't notice it: %v %s", err, out)
	}
	os.Symlink(settings, shop+"/link")

	box, err := sandbox.New(sandbox.Config{Dir: filepath.Join(home, ".local/state/cloudready-outpost/agent"), Folder: shop, Internet: sandbox.Allow, Helper: helper})
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	// Each says how it ended. The last one shows that the commands before really ran.
	agent := box.Agent("bash", "-c", `
python3 open.py `+socket+`; echo "the socket: $?"
python3 open.py link/socket; echo "a link: $?"
python3 open.py /proc/1/root`+socket+`; echo "another root: $?"
HOME=`+home+` ./outpost open; echo "our program: $?"
OUTPOST_HOME=`+settings+` ./outpost open; echo "our program, told where: $?"
echo "all tried"`)
	var said strings.Builder
	agent.Stdout, agent.Stderr = &said, &said
	if err := box.Start(agent); err != nil {
		t.Fatal(err)
	}
	agent.Wait()
	t.Log(said.String())
	for _, one := range []string{"the socket: 1", "a link: 1", "another root: 1", "our program: 1", "our program, told where: 1", "all tried"} {
		if !strings.Contains(said.String(), one+"\n") {
			t.Errorf("not %q", one)
		}
	}
	if n := opened.Load(); n != 0 {
		t.Errorf("an agent opened the window %d times", n)
	}
	if err := ToFront(socket, ""); err != nil || opened.Load() != 1 {
		t.Error("the person can't open it any more:", err)
	}
}
