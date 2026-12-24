//go:build windows

package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/oknormal/cloudready-outpost/internal/ask"
)

func missing() string { return "" }

func ready(<-chan struct{}) bool { return true }

// light says that the taskbar is light.
func light() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	value, _, err := k.GetIntegerValue("SystemUsesLightTheme")
	return err == nil && value == 1
}

func open(address string, _ func(string, ...any)) error {
	verb, _ := windows.UTF16PtrFromString("open")
	what, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, what, nil, nil, windows.SW_SHOWNORMAL)
}

var (
	taskDialog   = windows.NewLazySystemDLL("comctl32.dll").NewProc("TaskDialogIndirect")
	sendMessage  = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")
	setWindowPos = windows.NewLazySystemDLL("user32.dll").NewProc("SetWindowPos")
)

// Which button was pressed. Esc and the cross give another number.
const (
	yes   = 101
	no    = 102
	other = 103
)

// Those that are on the screen, by a number that the system passes on. There is one callback for all, because Go can't free one.
var (
	dialogs    sync.Map
	lastDialog uintptr
	numbering  sync.Mutex
	onDialog   = sync.OnceValue(func() uintptr { return windows.NewCallback(dialogDoes) })
)

func dialogDoes(window, what, _, _, number uintptr) uintptr {
	const (
		created, timer      = 0, 4            // TDN_CREATED, TDN_TIMER
		clickButton, cancel = 0x0400 + 102, 2 // TDM_CLICK_BUTTON, IDCANCEL
		topmost             = ^uintptr(0)
		onlyOrder           = 0x1 | 0x2 | 0x10 // SWP_NOSIZE, SWP_NOMOVE, SWP_NOACTIVATE
	)
	switch what {
	case created: // a program in the background can't bring its window to the front otherwise
		setWindowPos.Call(window, topmost, 0, 0, 0, 0, onlyOrder)
	case timer: // comes five times a second
		if ctx, ok := dialogs.Load(number); ok && ctx.(context.Context).Err() != nil {
			sendMessage.Call(window, clickButton, cancel, 0)
		}
	}
	return 0
}

// question shows a task dialog, which can have its own words on the buttons. It needs version 6 of comctl32, which the manifest in
// cmd/outpost/rsrc_windows_*.syso asks for.
func question(ctx context.Context, q ask.Question) (ask.Answer, error) {
	if err := taskDialog.Find(); err != nil {
		return ask.None, err
	}
	numbering.Lock()
	lastDialog++
	number := lastDialog
	numbering.Unlock()
	dialogs.Store(number, ctx)
	defer dialogs.Delete(number)

	var pin runtime.Pinner
	defer pin.Unpin()
	var failed error
	text := func(s string) uint64 {
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			failed = err
			return 0
		}
		pin.Pin(p)
		return uint64(uintptr(unsafe.Pointer(p)))
	}
	// Both structures are packed (commctrl.h), so they are laid out by hand. Only for 64 bits.
	le := binary.LittleEndian
	all := []struct {
		id   uint32
		text string
	}{{yes, q.Yes}, {no, q.No}}
	if q.Other != "" {
		all = slices.Insert(all, 1, all[0])
		all[1].id, all[1].text = other, q.Other
	}
	buttons := make([]byte, 12*len(all))
	for i, one := range all {
		le.PutUint32(buttons[12*i:], one.id)
		le.PutUint64(buttons[12*i+4:], text(one.text))
	}
	pin.Pin(&buttons[0])
	config := make([]byte, 160)
	le.PutUint32(config[0:], uint32(len(config)))
	le.PutUint32(config[20:], 0x0008|0x0800) // TDF_ALLOW_DIALOG_CANCELLATION, TDF_CALLBACK_TIMER
	le.PutUint64(config[28:], text(name))
	le.PutUint64(config[44:], text(q.Title))
	le.PutUint64(config[52:], text(q.Text))
	le.PutUint32(config[60:], uint32(len(all)))
	le.PutUint64(config[64:], uint64(uintptr(unsafe.Pointer(&buttons[0]))))
	le.PutUint32(config[72:], no) // the one that Enter presses
	le.PutUint64(config[140:], uint64(onDialog()))
	le.PutUint64(config[148:], uint64(number))
	if failed != nil {
		return ask.None, failed
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var pressed int32
	result, _, _ := taskDialog.Call(uintptr(unsafe.Pointer(&config[0])), uintptr(unsafe.Pointer(&pressed)), 0, 0)
	switch {
	case result != 0:
		return ask.None, fmt.Errorf("the dialog couldn't be shown: 0x%x", uint32(result))
	case pressed == yes:
		return ask.Yes, nil
	case pressed == no:
		return ask.No, nil
	case pressed == other:
		return ask.Other, nil
	}
	return ask.None, nil
}

var (
	browseForFolder = windows.NewLazySystemDLL("shell32.dll").NewProc("SHBrowseForFolderW")
	pathFromList    = windows.NewLazySystemDLL("shell32.dll").NewProc("SHGetPathFromIDListW")
)

// browseInfo is BROWSEINFOW of shlobj_core.h.
type browseInfo struct {
	owner       uintptr
	root        uintptr
	displayName *uint16
	title       *uint16
	flags       uint32
	callback    uintptr
	parameter   uintptr
	image       int32
}

// chooseFolder shows the folder dialog of the shell. It can't be taken away from outside, so when ctx ends, nobody waits for it any more, and it
// goes with the program. It always starts at the top, and not at `from`.
func chooseFolder(ctx context.Context, prompt, _ string) (string, error) {
	if err := browseForFolder.Find(); err != nil {
		return "", err
	}
	title, err := windows.UTF16PtrFromString(prompt)
	if err != nil {
		return "", err
	}
	type result struct {
		folder string
		err    error
	}
	chosen := make(chan result, 1)
	go func() {
		runtime.LockOSThread()                                                                                         // never unlocked: the thread was set up for the shell, and ends with this
		if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) { // 1 says that it was done before
			chosen <- result{err: err}
			return
		}
		defer windows.CoUninitialize()
		var shown [windows.MAX_PATH]uint16
		info := browseInfo{displayName: &shown[0], title: title, flags: 0x0001 | 0x0040} // BIF_RETURNONLYFSDIRS, BIF_NEWDIALOGSTYLE
		list, _, _ := browseForFolder.Call(uintptr(unsafe.Pointer(&info)))
		if list == 0 {
			chosen <- result{} // it was closed
			return
		}
		defer windows.CoTaskMemFree(*(*unsafe.Pointer)(unsafe.Pointer(&list)))
		var path [windows.MAX_PATH]uint16
		if ok, _, _ := pathFromList.Call(list, uintptr(unsafe.Pointer(&path[0]))); ok == 0 {
			chosen <- result{err: errors.New("what was chosen has no path")}
			return
		}
		chosen <- result{folder: windows.UTF16ToString(path[:])}
	}()
	select {
	case one := <-chosen:
		return one.folder, one.err
	case <-ctx.Done():
		return "", nil
	}
}

func screen() []string { return os.Environ() }
