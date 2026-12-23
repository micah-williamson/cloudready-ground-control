package background

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The service starts this test program with "run". It leaves a file, and stays until it is told to end, as Ground Control does with "stop". While it
// runs, it keeps writing to a file of its own, so that the test sees whether it does. It ends by itself after a minute.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "run" {
		program, _ := os.Executable()
		os.WriteFile(program+".ran", []byte(os.Getenv("PATH")), 0o600)
		alive := program + ".alive-" + strconv.Itoa(os.Getpid())
		for i := range 600 {
			if _, err := os.Stat(program + ".end"); err == nil {
				return
			}
			os.WriteFile(alive, []byte(strconv.Itoa(i)), 0o600)
			time.Sleep(time.Second / 10)
		}
		return
	}
	os.Exit(m.Run())
}

// running counts how many of the program write to their files right now.
func running(program string) (count int) {
	written := func() map[string]string {
		files, _ := filepath.Glob(program + ".alive-*")
		all := map[string]string{}
		for _, file := range files {
			data, _ := os.ReadFile(file)
			all[file] = string(data)
		}
		return all
	}
	before := written()
	time.Sleep(time.Second / 2)
	for file, now := range written() {
		if now != before[file] {
			count++
		}
	}
	return count
}

func TestUnit(t *testing.T) {
	got := unit(`/home/sam/my $tools/100%/ground-control`, []variable{{"PATH", `/usr/bin:/home/sam/a "b"\c`}})
	for _, line := range []string{
		`ExecStart="/home/sam/my $$tools/100%%/ground-control" run`, `Environment="PATH=/usr/bin:/home/sam/a \"b\"\\c"`, "WantedBy=default.target",
	} {
		if !strings.Contains(got, "\n"+line+"\n") {
			t.Errorf("%s isn't in\n%s", line, got)
		}
	}
	if got := unit("/x", []variable{{"PATH", "a\nExecStart=/bad"}}); strings.Contains(got, "\nExecStart=/bad") {
		t.Errorf("a line got in:\n%s", got)
	}
}

func TestFilesThatAreXML(t *testing.T) {
	const program = `/Users/sam/<a> & "b"/ground-control`
	for name, text := range map[string]string{
		"LaunchAgent": agent("dev.example", program, []variable{{"PATH", "/a&b"}}),
		"task":        strings.Replace(task("S-1-5-21-1", `C:\Windows\System32\conhost.exe`, program), "UTF-16", "UTF-8", 1),
	} {
		found := false
		for d := xml.NewDecoder(strings.NewReader(text)); ; {
			token, err := d.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if words, ok := token.(xml.CharData); ok && strings.Contains(string(words), program) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: the program isn't in it", name)
		}
	}
}

// TestAtLogin uses the real systemd, launchd or task scheduler of the account. So it only runs where nobody minds, such as on GitHub.
func TestAtLogin(t *testing.T) {
	if os.Getenv("GROUND_CONTROL_TEST_LOGIN") != "1" {
		t.Skip("it changes what starts at login on this computer. Set GROUND_CONTROL_TEST_LOGIN=1 to run it")
	}
	// A copy, because what is started outlives this program for a moment.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := os.MkdirTemp("", "ground control")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(folder) })
	program := filepath.Join(folder, "test.exe")
	if err := os.WriteFile(program, data, 0o700); err != nil {
		t.Fatal(err)
	}
	ran := func() bool {
		for range 100 {
			if _, err := os.Stat(program + ".ran"); err == nil {
				return true
			}
			time.Sleep(time.Second / 5)
		}
		return false
	}
	runs := func(want int) {
		t.Helper()
		got := running(program)
		for end := time.Now().Add(20 * time.Second); got != want && time.Now().Before(end); got = running(program) {
		}
		if got != want {
			t.Errorf("%d run, not %d", got, want)
		}
	}
	installs := func() {
		t.Helper()
		os.Remove(program + ".ran")
		if err := install(program); err != nil {
			remove()
			if strings.Contains(err.Error(), "there is no systemd") {
				t.Skip(err)
			}
			t.Fatal(err)
		}
		if !ran() {
			t.Error("it was never started")
		}
	}
	ends := func() {
		t.Helper()
		if err := os.WriteFile(program+".end", nil, 0o600); err != nil {
			t.Fatal(err)
		}
		runs(0)
		os.Remove(program + ".end")
	}

	installs()
	runs(1)
	installs() // while it runs
	// The new one takes the place of the first. Not on Windows: stopping a task there leaves the program running, so Ground Control ends by itself
	// before, and it never runs twice.
	if runtime.GOOS != "windows" {
		runs(1)
	}
	ends()
	installs() // as with "stop" and then "start"
	runs(1)
	ends()        // as "uninstall" does before it removes the service
	for range 2 { // the second time there is nothing
		if err := (AtLogin{}).Remove(); err != nil {
			t.Error(err)
		}
	}
	if installed() {
		t.Error("it still starts at login")
	}
}

func TestDetached(t *testing.T) {
	if err := (Detached{}).Install(filepath.Join(t.TempDir(), "nothing")); err == nil || errors.Is(err, ErrOnlyNow) {
		t.Errorf("%v", err)
	}
}
