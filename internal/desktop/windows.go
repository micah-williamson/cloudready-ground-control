//go:build windows

package desktop

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/micah-williamson/cloudready-ground-control/internal/ask"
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
	yes = 101
	no  = 102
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
// cmd/ground-control/rsrc_windows_*.syso asks for.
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
	buttons := make([]byte, 24)
	le.PutUint32(buttons[0:], yes)
	le.PutUint64(buttons[4:], text(q.Yes))
	le.PutUint32(buttons[12:], no)
	le.PutUint64(buttons[16:], text(q.No))
	pin.Pin(&buttons[0])
	config := make([]byte, 160)
	le.PutUint32(config[0:], uint32(len(config)))
	le.PutUint32(config[20:], 0x0008|0x0800) // TDF_ALLOW_DIALOG_CANCELLATION, TDF_CALLBACK_TIMER
	le.PutUint64(config[28:], text(name))
	le.PutUint64(config[44:], text(q.Title))
	le.PutUint64(config[52:], text(q.Text))
	le.PutUint32(config[60:], 2)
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
	}
	return ask.None, nil
}

func screen() []string { return os.Environ() }
