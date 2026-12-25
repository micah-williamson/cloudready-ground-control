//go:build linux

package apps

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
)

func TestAmongTheApps(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "not/a/full/path")
	odd := filepath.Join(home, "it's 100% \"$HOME\" `x`")
	o := OfPerson{Icon: pretend, Folder: filepath.Join(home, "settings")}
	program := filepath.Join(odd, "outpost")
	os.MkdirAll(odd, 0o755)
	os.WriteFile(program, []byte("#!/bin/sh\necho \"$0 $*\" > \""+home+"/ran\"\n"), 0o755)
	if err := o.Add(program); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".local/share/applications/cloudready-outpost.desktop")
	first, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if icon, _ := os.ReadFile(o.icon()); len(icon) != 256 {
		t.Error("no icon")
	}
	if check, err := exec.LookPath("desktop-file-validate"); err == nil {
		if out, err := exec.Command(check, file).CombinedOutput(); err != nil || len(out) > 0 {
			t.Errorf("%v: %s", err, out)
		}
	}
	if gio, err := exec.LookPath("gio"); err == nil { // reads Exec as GNOME does
		if out, err := exec.Command(gio, "launch", file).CombinedOutput(); err != nil {
			t.Logf("gio: %v: %s", err, out)
		} else {
			fake.Eventually(t, "it runs "+program+" open", func() bool {
				ran, _ := os.ReadFile(home + "/ran")
				return string(ran) == program+" open\n"
			})
		}
	}

	// Again changes nothing, and after an update it runs the new one
	if err := o.Add(program); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.Stat(file); !os.SameFile(first, again) {
		t.Error("written although nothing is different")
	}
	if err := o.Add("/opt/outpost"); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(file); !strings.Contains(string(text), "TryExec=/opt/outpost\n") {
		t.Errorf("%s", text)
	}

	for range 2 {
		if err := o.Remove(); err != nil {
			t.Fatal(err)
		}
	}
	for _, folder := range []string{filepath.Dir(file), o.Folder} {
		if left, _ := os.ReadDir(folder); len(left) > 0 {
			t.Error("left:", left)
		}
	}
}
