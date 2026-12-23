package claude

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oknormal/cloudready-ground-control/internal/agents"
	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/remote"
)

// oldest is the version that this was tried with. An older one could leave out a setting that it doesn't know, without saying so.
const oldest = "2.1.356"

// Installed gives the full path of the installed Claude Code, without links.
func Installed() (string, error) { return find() }

// find gives the full path of the installed Claude Code, without links.
func find() (string, error) {
	program, err := exec.LookPath("claude")
	if err != nil { // A service can have a shorter PATH than a terminal
		home, _ := os.UserHomeDir()
		places := []string{filepath.Join(home, ".local/bin/claude"), filepath.Join(home, ".claude/local/claude"), "/usr/local/bin/claude", "/opt/homebrew/bin/claude"}
		if runtime.GOOS == "windows" {
			places = []string{filepath.Join(home, ".local", "bin", "claude.exe")}
		}
		i := slices.IndexFunc(places, func(p string) bool { info, err := os.Stat(p); return err == nil && !info.IsDir() })
		if i < 0 {
			return "", &agents.Failure{Reason: protocol.NotInstalled, Err: errors.New("Claude Code isn't installed, or not where programs are looked for")}
		}
		program = places[i]
	}
	if program, err = filepath.Abs(program); err == nil {
		program, err = filepath.EvalSymlinks(program)
	}
	if err != nil {
		return "", &agents.Failure{Reason: protocol.NotInstalled, Err: err}
	}
	if runtime.GOOS == "windows" {
		program = behindScript(program)
	}
	return program, nil
}

// behindScript gives the program that a script of npm starts. In the sandbox of Windows, a script has no shell that could run it.
func behindScript(program string) string {
	if !slices.Contains([]string{".cmd", ".bat", ".ps1"}, strings.ToLower(filepath.Ext(program))) {
		return program
	}
	real := filepath.Join(filepath.Dir(program), "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
	if info, err := os.Stat(real); err != nil || info.IsDir() {
		return program
	}
	return real
}

// ready says why Claude Code can't start: it is too old, or nobody is logged in.
func ready(ctx context.Context, program string, env []string) error {
	said, err := ask(ctx, program, env, "--version")
	if err != nil {
		return &agents.Failure{Reason: protocol.NotInstalled, Err: fmt.Errorf("Claude Code doesn't start: %w", err)}
	}
	if version := number.FindString(said); older(version, oldest) {
		return &agents.Failure{Reason: protocol.Outdated, Err: fmt.Errorf("Claude Code is version %q, and has to be %s or newer. Run \"claude update\"", version, oldest)}
	}
	said, _ = ask(ctx, program, env, "auth", "status") // ends with 1 when nobody is
	var login struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	// Without an answer that this knows, it starts, and says it by itself
	if json.Unmarshal([]byte(said), &login) == nil && login.LoggedIn != nil && !*login.LoggedIn {
		return notLoggedIn()
	}
	return nil
}

func notLoggedIn() error {
	return &agents.Failure{Reason: protocol.NotLoggedIn, Err: errors.New("Claude Code isn't logged in. Run \"claude\" in a terminal, and then /login")}
}

func ask(ctx context.Context, program string, env []string, args ...string) (string, error) {
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = append(remote.Environment(), env...)
	cmd.Dir = os.TempDir() // and not where a project could have a say
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

var number = regexp.MustCompile(`\d+\.\d+\.\d+`)

func older(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	if len(as) != 3 {
		return true
	}
	for i := range 3 {
		x, _ := strconv.Atoi(as[i])
		y, _ := strconv.Atoi(bs[i])
		if x != y {
			return x < y
		}
	}
	return false
}
