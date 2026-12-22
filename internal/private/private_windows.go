package private

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

func onlyMine(string, os.FileMode) error { return nil }

func othersCanWrite(os.FileInfo) bool { return false }

// TryLock takes the lock, or says ErrLocked: a file that is opened without sharing can't be opened a second time.
func TryLock(path string) (unlock func(), err error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const inUse = syscall.Errno(32) // ERROR_SHARING_VIOLATION
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, inUse) {
		return nil, ErrLocked
	}
	if err != nil {
		return nil, err
	}
	return func() { syscall.CloseHandle(handle) }, nil
}

// Go itself uses this library too, and so always loads it from the folder of the system.
var (
	crypt32   = syscall.NewLazyDLL("crypt32.dll")
	protect   = crypt32.NewProc("CryptProtectData")
	unprotect = crypt32.NewProc("CryptUnprotectData")
)

type blob struct {
	size uint32
	data *byte
}

// Seal encrypts with a key that Windows keeps for this person on this computer, so a copy of the file is worth nothing elsewhere.
func Seal(secret []byte) ([]byte, error) { return crypt(protect, secret) }

// Unseal is the way back.
func Unseal(sealed []byte) ([]byte, error) { return crypt(unprotect, sealed) }

func crypt(how *syscall.LazyProc, data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to encrypt or decrypt")
	}
	const noQuestions = 1 // CRYPTPROTECT_UI_FORBIDDEN
	in, out := blob{uint32(len(data)), &data[0]}, blob{}
	if ok, _, err := how.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, noQuestions, uintptr(unsafe.Pointer(&out))); ok == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.data)))
	return append([]byte(nil), unsafe.Slice(out.data, out.size)...), nil
}

// Administrator says whether this program has the rights of one ("Run as administrator").
func Administrator() bool {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer token.Close()
	const elevation = 20 // TokenElevation
	var elevated, size uint32
	err = syscall.GetTokenInformation(token, elevation, (*byte)(unsafe.Pointer(&elevated)), 4, &size)
	return err == nil && elevated != 0
}
