//go:build linux

package background

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installed says whether something starts Ground Control at the next login.
func installed() bool {
	for _, of := range []func() (string, error){unitFile, entryFile} {
		if file, err := of(); err == nil {
			if _, err := os.Lstat(file); err == nil {
				return true
			}
		}
	}
	return false
}

func TestEntry(t *testing.T) {
	got := entry(`/home/sam/my $tools/100%/ground-control`, []variable{{"PATH", "/usr/bin:/home/sam/`a` \"b\"\\c\nExec=/bad"}})
	want := "\nExec=env \"PATH=/usr/bin:/home/sam/\\\\`a\\\\` \\\\\"b\\\\\"\\\\\\\\c\\nExec=/bad\" \"/home/sam/my \\\\$tools/100%%/ground-control\" run\n"
	if !strings.Contains(got, want) {
		t.Errorf("%s isn't in\n%s", want, got)
	}
}

// An imitation of a system without systemd: this program is started at once, and by the desktop later.
func TestWithoutSystemd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	validate, _ := exec.LookPath("desktop-file-validate")
	t.Setenv("PATH", t.TempDir()) // no systemctl
	program := filepath.Join(home, `ground "control" $1`)
	if err := os.WriteFile(program, []byte("#!/bin/sh\n: > \""+home+"/ran\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".config/autostart/ground-control.desktop")

	t.Setenv("XDG_CURRENT_DESKTOP", "sway")
	if err := (AtLogin{}).Install(program); !errors.Is(err, ErrOnlyNow) {
		t.Errorf("without a desktop that starts it: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("there is a file that nothing reads")
	}

	started := func() {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if os.Remove(home+"/ran") == nil {
				return
			}
			if time.Now().After(end) {
				t.Fatal("it was never started")
			}
		}
	}
	started()

	t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:GNOME")
	for range 2 {
		if err := (AtLogin{}).Install(program); err != nil {
			t.Fatal(err)
		}
		started()
	}
	if validate != "" {
		if said, err := exec.Command(validate, file).CombinedOutput(); err != nil {
			t.Errorf("%v: %s", err, said)
		}
	}
	for range 2 { // the second time there is nothing
		if err := (AtLogin{}).Remove(); err != nil {
			t.Error(err)
		}
	}
	if left, _ := os.ReadDir(home + "/.config"); len(left) > 0 {
		t.Errorf("%v is left", left)
	}
}
