package hold

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test is also the program in between, an agent, what the agent starts, and a Ground Control that crashes.
func TestMain(m *testing.M) {
	Hook()
	self, _ := os.Executable()
	role := ""
	if len(os.Args) > 1 {
		role = os.Args[1]
	}
	switch role {
	case "sleeper":
		time.Sleep(time.Minute)
	case "agent": // with one that is left alone by the program that started it
		if len(os.Args) > 2 {
			exec.Command(self, "sleeper").Start()
			fmt.Println("ready")
			return
		}
		cmd := exec.Command(self, "agent", "alone")
		cmd.Stdout = os.Stdout
		cmd.Run()
		exec.Command(self, "sleeper").Start()
		time.Sleep(time.Minute)
	case "crash":
		cmd, _, ready := begin(self)
		<-ready
		fmt.Println(cmd.Process.Pid)
		os.Exit(1)
	default:
		os.Exit(m.Run())
	}
}

func begin(self string) (*exec.Cmd, *Held, chan bool) {
	argv := Around(self, []string{self, "agent"})
	cmd := exec.Command(argv[0], argv[1:]...)
	held, err := Prepare(cmd)
	if err != nil {
		panic(err)
	}
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	if err := held.Started(cmd); err != nil {
		panic(err)
	}
	ready := make(chan bool)
	go func() { bufio.NewReader(out).ReadString('\n'); time.Sleep(200 * time.Millisecond); ready <- true }()
	return cmd, held, ready
}

// left counts the programs that this test started.
func left(t *testing.T, self string) int {
	t.Helper()
	var out []byte
	var err error
	if runtime.GOOS == "windows" {
		out, err = exec.Command("tasklist", "/fo", "csv", "/nh").Output()
		return strings.Count(string(out), "hold.test") - 1
	}
	out, err = exec.Command("ps", "-axo", "args=").Output()
	if err != nil {
		t.Skip("no ps")
	}
	n := 0
	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, self+" ") && (strings.Contains(line, "sleeper") || strings.Contains(line, "agent")) {
			n++
		}
	}
	return n
}

func gone(t *testing.T, self string) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); left(t, self) > 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d stayed behind", left(t, self))
		}
	}
}

func TestEnd(t *testing.T) {
	self, _ := os.Executable()
	cmd, held, ready := begin(self)
	<-ready
	if n := left(t, self); n < 2 {
		t.Fatalf("only %d run", n)
	}
	held.End()
	cmd.Wait()
	if runtime.GOOS == "darwin" {
		t.Skip("one that was left alone isn't found on a Mac")
	}
	gone(t, self)
}

func TestCrash(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("one that was left alone isn't found on a Mac")
	}
	self, _ := os.Executable()
	exec.Command(self, "crash").Run()
	gone(t, self)
}
