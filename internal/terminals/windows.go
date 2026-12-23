//go:build windows

package terminals

import (
	"context"
	"errors"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// NOT TRIED on Windows by hand.

var errCantHold = errors.New("a process can't be held on this system") // it never comes here

func processes() ([]process, error) {
	list, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(list)
	var all []process
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(list, &entry); err == nil; err = windows.Process32Next(list, &entry) {
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err != nil {
			continue // of the system, or of somebody else
		}
		if started, err := since(handle); err == nil {
			all = append(all, process{identity{int(entry.ProcessID), started}, int(entry.ParentProcessID)})
		}
		windows.CloseHandle(handle)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return all, nil
}

func since(handle windows.Handle) (uint64, error) {
	var created, exited, kernel, person windows.Filetime
	err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &person)
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), err
}

// opened is a process that can't be taken for another one: while this handle is open, nobody else gets its number.
type opened struct {
	pid    uint32
	handle windows.Handle
}

func open(id identity) (*opened, error) {
	if id.pid <= 4 {
		return nil, errGone
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(id.pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil, errGone
	}
	if err != nil {
		return nil, err
	}
	o := &opened{uint32(id.pid), handle}
	if started, err := since(handle); err != nil || started != id.started || !o.there() {
		o.close()
		return nil, errGone
	}
	if !own(handle) {
		o.close()
		return nil, errors.New("it belongs to another user")
	}
	return o, nil
}

// own is a variable for the tests, which can't be somebody else.
var own = func(handle windows.Handle) bool {
	var token windows.Token
	if windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	its, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	mine, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && its.User.Sid.Equals(mine.User.Sid)
}

func (o *opened) close() { windows.CloseHandle(o.handle) }

func (o *opened) program() (string, error) {
	buffer := make([]uint16, 32768)
	n := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(o.handle, 0, &buffer[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buffer[:n]), nil
}

// text is a UNICODE_STRING. The address is a number here, because it can be one of another process.
type text struct {
	length, most uint16
	address      uintptr
}

func (o *opened) arguments() ([]string, error) {
	buffer := make([]uint64, 1024) // so that it begins where a text can
	for range 4 {
		size := uint32(len(buffer) * 8)
		var needs uint32
		err := windows.NtQueryInformationProcess(o.handle, windows.ProcessCommandLineInformation, unsafe.Pointer(&buffer[0]), size, &needs)
		if err != nil && needs > size {
			buffer = make([]uint64, needs/8+1)
			continue
		}
		if err != nil {
			return nil, err
		}
		line := (*text)(unsafe.Pointer(&buffer[0]))
		from := line.address - uintptr(unsafe.Pointer(&buffer[0])) // it is in the same buffer
		if from > uintptr(size) || from+uintptr(line.length) > uintptr(size) {
			break
		}
		all := unsafe.Slice((*uint16)(unsafe.Pointer(&buffer[0])), size/2)
		return windows.DecomposeCommandLine(windows.UTF16ToString(all[from/2 : (from+uintptr(line.length))/2]))
	}
	return nil, errors.New("the system doesn't give its command line")
}

// folder is only in the memory of the process: in its PEB, there are its parameters, and in those the folder.
func (o *opened) folder(context.Context) (string, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, o.pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	var basics struct { // PROCESS_BASIC_INFORMATION
		_    uintptr
		peb  uintptr
		more [4]uintptr
	}
	if err := windows.NtQueryInformationProcess(handle, windows.ProcessBasicInformation, unsafe.Pointer(&basics), uint32(unsafe.Sizeof(basics)), nil); err != nil {
		return "", err
	}
	read := func(address uintptr, into *byte, size uintptr) error {
		var n uintptr
		err := windows.ReadProcessMemory(handle, address, into, size, &n)
		if err == nil && n != size {
			err = errors.New("the memory of the process can't be read")
		}
		return err
	}
	var parameters uintptr
	if err := read(basics.peb+unsafe.Offsetof(windows.PEB{}.ProcessParameters), (*byte)(unsafe.Pointer(&parameters)), unsafe.Sizeof(parameters)); err != nil {
		return "", err
	}
	var folder text
	if err := read(parameters+unsafe.Offsetof(windows.RTL_USER_PROCESS_PARAMETERS{}.CurrentDirectory), (*byte)(unsafe.Pointer(&folder)), unsafe.Sizeof(folder)); err != nil {
		return "", err
	}
	if folder.length < 2 {
		return "", errors.New("the system doesn't give its folder")
	}
	path := make([]uint16, folder.length/2)
	if err := read(folder.address, (*byte)(unsafe.Pointer(&path[0])), uintptr(len(path)*2)); err != nil {
		return "", err
	}
	return filepath.Clean(windows.UTF16ToString(path)), nil
}

func (o *opened) there() bool {
	is, err := windows.WaitForSingleObject(o.handle, 0)
	return err == nil && is == uint32(windows.WAIT_TIMEOUT)
}

// end closes the process. A program in a console has no signal like SIGTERM: Ctrl+C would also reach the shell and all else in that terminal.
func (o *opened) end() error {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, o.pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return windows.TerminateProcess(handle, 1)
}

func (o *opened) ended(ctx context.Context, most time.Duration) bool {
	for end := time.Now().Add(most); time.Now().Before(end) && ctx.Err() == nil; {
		if is, err := windows.WaitForSingleObject(o.handle, 50); err == nil && is == windows.WAIT_OBJECT_0 {
			return true
		}
	}
	return !o.there()
}
