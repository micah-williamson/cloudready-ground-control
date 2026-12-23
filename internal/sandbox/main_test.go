//go:build linux || darwin || windows

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// These run real agents (small scripts) in real boxes. They need bwrap and pasta on Linux, and a Windows with the sandbox:
//
//	GROUND_CONTROL_TEST_TOOLS        a folder with pasta, when it isn't installed
//	GROUND_CONTROL_TEST_PLAYWRIGHT   a node_modules with playwright-core, for the test with a browser
//	GROUND_CONTROL_TEST_CLAUDE       Windows: the program of Claude Code, for the test with it
//	GROUND_CONTROL_TEST_HELPER       testdata/helper, when it is built already
//	GROUND_CONTROL_TEST_REQUIRE=1    fail instead of leaving a test out
var helper string

func TestMain(m *testing.M) {
	if tools := os.Getenv("GROUND_CONTROL_TEST_TOOLS"); tools != "" {
		os.Setenv("PATH", tools+string(filepath.ListSeparator)+os.Getenv("PATH"))
	}
	if helper = os.Getenv("GROUND_CONTROL_TEST_HELPER"); helper != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "gc-helper-")
	if err != nil {
		panic(err)
	}
	helper = filepath.Join(dir, "helper")
	if runtime.GOOS == "windows" {
		helper += ".exe"
	}
	build := exec.Command("go", "build", "-o", helper, "./testdata/helper")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
