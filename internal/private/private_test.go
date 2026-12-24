package private

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestFilesAreOnlyForThePerson(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "a", "b")
	if err := Folder(folder); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "file")
	for _, text := range []string{"one", "two"} {
		if err := Write(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if data, err := Read(path, 3); err != nil || string(data) != text {
			t.Errorf("%q, %v", data, err)
		}
	}
	if _, err := Read(path, 2); err == nil {
		t.Error("read a file that is too large")
	}
	if all, _ := os.ReadDir(folder); len(all) != 1 {
		t.Errorf("something is left: %v", all)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for name, want := range map[string]os.FileMode{folder: 0o700, path: 0o600} {
		if info, _ := os.Stat(name); info.Mode().Perm() != want {
			t.Errorf("%s has %v", name, info.Mode())
		}
	}
	os.Chmod(folder, 0o755)
	if err := Folder(folder); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(folder); info.Mode().Perm() != 0o700 {
		t.Error("a folder that was open stayed open")
	}
	os.Chmod(path, 0o620)
	if _, err := Read(path, 10); err == nil {
		t.Error("read a file that others can write")
	}
}

func TestOneLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLock(path); !errors.Is(err, ErrLocked) {
		t.Errorf("a second lock: %v", err)
	}
	unlock()
	again, err := TryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestSeal(t *testing.T) {
	sealed, err := Seal([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && bytes.Contains(sealed, []byte("secret")) {
		t.Error("it isn't encrypted")
	}
	if open, err := Unseal(sealed); err != nil || string(open) != "secret" {
		t.Errorf("%q, %v", open, err)
	}
	Administrator() // doesn't break
}

// Windows refuses to open a file in the moment that it is replaced. That must not look like settings that can't be read.
func TestReadWhileItIsReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := Write(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() {
		for range 300 {
			if err := Write(path, []byte("one")); err != nil {
				written <- err
				return
			}
		}
		written <- nil
	}()
	for {
		if data, err := Read(path, 10); err != nil || string(data) != "one" {
			t.Fatalf("%q, %v", data, err)
		}
		select {
		case err := <-written:
			if err != nil {
				t.Error(err)
			}
			return
		case <-time.After(time.Millisecond):
		}
	}
}
