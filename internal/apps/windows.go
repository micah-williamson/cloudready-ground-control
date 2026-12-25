//go:build windows

package apps

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func shortcut() (string, error) {
	menu, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	return filepath.Join(menu, Name+".lnk"), err
}

// Icon gives the file with the icon, once Add made it. folder is that of Outpost.
func Icon(folder string) string { return filepath.Join(folder, "icon.ico") }

func (o OfPerson) icon() string { return Icon(o.Folder) }

// Add makes the entry in the Start menu. conhost runs Outpost without a window for its text, as the scheduled task does.
func (o OfPerson) Add(program string) error {
	file, err := shortcut()
	if err != nil {
		return err
	}
	if err := keep(o.icon(), ico(o.Icon), 0o644); err != nil {
		return err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	return link(file, filepath.Join(system, "conhost.exe"), `--headless "`+program+`" open`, o.icon())
}

func (o OfPerson) Remove() error {
	file, err := shortcut()
	if err != nil {
		return err
	}
	return errors.Join(gone(file), gone(o.icon()))
}

var (
	create = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

	shellLink   = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}} // CLSID_ShellLink
	isLink      = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}} // IShellLinkW
	isPersisted = windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}} // IPersistFile
)

// The numbers of the functions, from shobjidl_core.h and objidl.h.
const (
	query, release = 0, 2

	setDescription  = 7
	setArguments    = 11
	setIconLocation = 17
	setPath         = 20

	save = 6
)

type object struct{ functions *[21]uintptr }

//go:uintptrescapes
func (o *object) call(number int, values ...uintptr) error {
	result, _, _ := syscall.SyscallN(o.functions[number], append([]uintptr{uintptr(unsafe.Pointer(o))}, values...)...)
	return failed(result)
}

func failed(result uintptr) error {
	if int32(result) < 0 {
		return fmt.Errorf("the entry in the Start menu couldn't be made: 0x%x", uint32(result))
	}
	return nil
}

// link writes a shortcut. The shell has no other way for that than COM.
func link(file, program, arguments, icon string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); {
	case err == nil || err == syscall.Errno(1): // 1 says that it was done before
		defer windows.CoUninitialize()
	default:
		return err
	}
	const inProcess = 1 // CLSCTX_INPROC_SERVER
	var one *object
	result, _, _ := create.Call(uintptr(unsafe.Pointer(&shellLink)), 0, inProcess, uintptr(unsafe.Pointer(&isLink)), uintptr(unsafe.Pointer(&one)))
	if err := failed(result); err != nil {
		return err
	}
	defer one.call(release)
	for _, set := range []struct {
		number int
		text   string
	}{{setPath, program}, {setArguments, arguments}, {setDescription, about}, {setIconLocation, icon}} {
		text, err := windows.UTF16PtrFromString(set.text)
		if err != nil {
			return err
		}
		if err := one.call(set.number, uintptr(unsafe.Pointer(text)), 0); err != nil { // only SetIconLocation has the second one: which icon of the file
			return err
		}
	}
	var persisted *object
	if err := one.call(query, uintptr(unsafe.Pointer(&isPersisted)), uintptr(unsafe.Pointer(&persisted))); err != nil {
		return err
	}
	defer persisted.call(release)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	return persisted.call(save, uintptr(unsafe.Pointer(to)), 1)
}
