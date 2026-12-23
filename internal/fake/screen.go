package fake

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// LeaveOut skips a test that can't run here, or fails with GROUND_CONTROL_TEST_REQUIRE=1.
func LeaveOut(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("GROUND_CONTROL_TEST_REQUIRE") != "" {
		t.Fatal(why)
	}
	t.Skip(why)
}

// Screen starts a hidden X server, and gives the variables with which a program finds it. Another one can be in GROUND_CONTROL_TEST_SCREEN, such as
// "WAYLAND_DISPLAY=/tmp/x/wayland-0".
func Screen(t *testing.T) []string {
	t.Helper()
	if own := os.Getenv("GROUND_CONTROL_TEST_SCREEN"); own != "" {
		return strings.Fields(own)
	}
	program, err := exec.LookPath("Xvfb")
	if err != nil {
		LeaveOut(t, "there is no Xvfb")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(t.TempDir(), "key")
	// The number isn't known yet. The server takes a key for any, and the clients look for theirs
	const secret = "00112233445566778899aabbccddeeff"
	add := func(display string) {
		if out, err := exec.Command("xauth", "-f", key, "add", display, ".", secret).CombinedOutput(); err != nil {
			LeaveOut(t, fmt.Sprintf("xauth: %v %s", err, out))
		}
	}
	add(":0")
	x := exec.Command(program, "-displayfd", "3", "-screen", "0", "1280x800x24", "-nolisten", "tcp", "-extension", "GLX", "-noreset", "-auth", key)
	x.ExtraFiles = []*os.File{w}
	if err := x.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Process.Kill(); x.Wait() })
	w.Close()
	number, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatal("Xvfb: ", err)
	}
	display := ":" + strings.TrimSpace(number)
	add(display)
	return []string{"DISPLAY=" + display, "XAUTHORITY=" + key, "PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
}
