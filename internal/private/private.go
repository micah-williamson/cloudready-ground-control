// Package private keeps files that only the person can read and write.
//
// On Linux and macOS that is by their rights: the folder has 0700 and each file 0600. On Windows it is by where they are: the local folder of the
// person's profile is closed to other people. Administrators can always read them, and so can every program that the person runs outside of a sandbox.
package private

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Unfinished is how the names of files start that were not completely written.
const Unfinished = ".new-"

// ErrLocked says that another program holds the lock.
var ErrLocked = errors.New("Outpost is running already, and uses this")

// Folder makes the folder if it isn't there, and closes it to everyone else.
func Folder(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return onlyMine(path, 0o700)
}

// Read gives a file, and refuses one that others could have written, or that has more than `most` bytes.
func Read(path string, most int64) ([]byte, error) {
	file, err := open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a file", path)
	}
	if othersCanWrite(info) {
		return nil, fmt.Errorf("other people on this computer can change %s. Look at what is in it, and then run: chmod 600 %q", path, path)
	}
	data, err := io.ReadAll(io.LimitReader(file, most+1))
	if err == nil && int64(len(data)) > most {
		err = fmt.Errorf("%s is too large", path)
	}
	return data, err
}

// Write replaces the file at once: whoever reads it gets all of the old one or all of the new one, also after a crash.
func Write(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), Unfinished+"*") // has 0600
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = replace(file.Name(), path)
	}
	if err != nil {
		os.Remove(file.Name())
	}
	return err
}

// replace tries for a moment: Windows refuses it while another program reads the file.
func replace(from, to string) error {
	return patient(func() error { return os.Rename(from, to) })
}

// open tries for a moment: Windows refuses it while the file is replaced.
func open(path string) (file *os.File, err error) {
	err = patient(func() error {
		file, err = os.Open(path)
		return err
	})
	return file, err
}

func patient(do func() error) error {
	err := do()
	for tries := 0; err != nil && !errors.Is(err, os.ErrNotExist) && runtime.GOOS == "windows" && tries < 20; tries++ {
		time.Sleep(10 * time.Millisecond)
		err = do()
	}
	return err
}

// Lock waits a few seconds for the lock at path. The system lets go of it when the program ends, however it ends.
func Lock(path string) (unlock func(), err error) {
	for range 100 {
		if unlock, err = TryLock(path); !errors.Is(err, ErrLocked) {
			return unlock, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, err
}
