//go:build unix

package private

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func onlyMine(path string, mode os.FileMode) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok && int(owner.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to someone else", path)
	}
	if info.Mode().Perm() == mode {
		return nil
	}
	return os.Chmod(path, mode)
}

func othersCanWrite(info os.FileInfo) bool { return info.Mode().Perm()&0o022 != 0 }

// TryLock takes the lock, or says ErrLocked.
func TryLock(path string) (unlock func(), err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return func() { file.Close() }, nil
}

// Seal does nothing here: the rights of the file are what protects it. See the readme for why it isn't in a keychain.
func Seal(secret []byte) ([]byte, error) { return secret, nil }

// Unseal is the way back.
func Unseal(sealed []byte) ([]byte, error) { return sealed, nil }

// Administrator says whether this program has the rights of one.
func Administrator() bool { return os.Geteuid() == 0 }
