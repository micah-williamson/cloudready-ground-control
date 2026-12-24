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
//	OUTPOST_TEST_TOOLS        a folder with pasta, when it isn't installed
//	OUTPOST_TEST_PLAYWRIGHT   a node_modules with playwright-core, for the test with a browser
//	OUTPOST_TEST_CLAUDE       Windows: the program of Claude Code, for the test with it
//	OUTPOST_TEST_DOCKER       Linux: a folder that keeps the programs of Docker, which are downloaded into it once, for the tests with it. These need the internet
//	OUTPOST_TEST_HELPER       a build of testdata/helper to use, such as one that has an AppArmor profile
//	OUTPOST_TEST_REQUIRE      fail instead of leaving a test out: "box" when boxes can't be made, "1" also without a browser or Claude Code
var helper string

func TestMain(m *testing.M) {
	if tools := os.Getenv("OUTPOST_TEST_TOOLS"); tools != "" {
		os.Setenv("PATH", tools+string(filepath.ListSeparator)+os.Getenv("PATH"))
	}
	if helper = os.Getenv("OUTPOST_TEST_HELPER"); helper != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "op-helper-")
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
	if p := os.Getenv("OUTPOST_TEST_HELPER"); p != "" {
		helper = p
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
