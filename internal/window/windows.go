//go:build windows

package window

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/oknormal/cloudready-outpost/internal/window/page"
)

// Window is the two windows of Outpost, for the rest of the program. They are in WebView2, which is a part of Windows 11.
type Window = inside

// New starts nothing yet. It only takes away what is left of the last time, when Outpost was ended before it could do that.
func New(c Config) *Window {
	os.RemoveAll(c.Folder)
	return newInside(c, system{later: later, on: func() bool { return windows.GetCurrentThreadId() == thread.id.Load() }, make: open}, page.HTML)
}

var (
	user = windows.NewLazySystemDLL("user32.dll")

	adjustRect      = user.NewProc("AdjustWindowRectExForDpi")
	createWindow    = user.NewProc("CreateWindowExW")
	defaultDoes     = user.NewProc("DefWindowProcW")
	destroyWindow   = user.NewProc("DestroyWindow")
	dispatch        = user.NewProc("DispatchMessageW")
	clientRect      = user.NewProc("GetClientRect")
	dpiOf           = user.NewProc("GetDpiForWindow")
	getMessage      = user.NewProc("GetMessageW")
	isMinimized     = user.NewProc("IsIconic")
	isMaximized     = user.NewProc("IsZoomed")
	loadImage       = user.NewProc("LoadImageW")
	sendMessage     = user.NewProc("SendMessageW")
	monitorInfo     = user.NewProc("GetMonitorInfoW")
	loadCursor      = user.NewProc("LoadCursorW")
	monitorAt       = user.NewProc("MonitorFromPoint")
	monitorOf       = user.NewProc("MonitorFromWindow")
	postMessage     = user.NewProc("PostMessageW")
	registerClass   = user.NewProc("RegisterClassExW")
	foreground      = user.NewProc("SetForegroundWindow")
	threadDPI       = user.NewProc("SetThreadDpiAwarenessContext")
	setLong         = user.NewProc("SetWindowLongPtrW")
	setPlace        = user.NewProc("SetWindowPos")
	showWindow      = user.NewProc("ShowWindow")
	translate       = user.NewProc("TranslateMessage")
	kernel          = windows.NewLazySystemDLL("kernel32.dll")
	moduleOf        = kernel.NewProc("GetModuleHandleW")
	copyMemory      = kernel.NewProc("RtlMoveMemory")
	className, _    = windows.UTF16PtrFromString("CloudReadyOutpostWindow")
	perMonitor      = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, which is -4
	onlyForMessages = ^uintptr(2) // HWND_MESSAGE, which is -3
)

const (
	wmMove           = 0x0003
	wmSize           = 0x0005
	wmActivate       = 0x0006
	wmClose          = 0x0010
	wmSettings       = 0x001a
	wmLeast          = 0x0024 // WM_GETMINMAXINFO
	wmIcon           = 0x0080
	wmDisplay        = 0x007e
	wmDPI            = 0x02e0
	wmLater          = 0x8000
	wsPopup          = 0x80000000
	wsFramed         = 0x00c80000 // WS_CAPTION and WS_SYSMENU
	wsApart          = 0x00cf0000 // WS_OVERLAPPEDWINDOW, so it can also be resized, minimized and maximized
	wsClips          = 0x02000000 // WS_CLIPCHILDREN
	wsNotInTaskbar   = 0x00000080 // WS_EX_TOOLWINDOW
	wsInTaskbar      = 0x00040000 // WS_EX_APPWINDOW
	gwStyle          = ^uintptr(15)
	gwExtended       = ^uintptr(19)
	placeTop         = uintptr(0)
	placeAlwaysTop   = ^uintptr(0)
	placeNotAlways   = ^uintptr(1)
	placeSameSize    = 0x0001
	placeSamePlace   = 0x0002
	placeSameOrder   = 0x0004
	placeSameFocus   = 0x0010
	placeNewFrame    = 0x0020
	placeShow        = 0x0040
	nearestMonitor   = 2
	primaryMonitor   = 1
	showRestored     = 9
	imageIcon        = 1
	imageFromFile    = 0x0010
	darkTitle        = 20   // DWMWA_USE_IMMERSIVE_DARK_MODE
	browserEndsIn    = 2000 // milliseconds
	folderIsGoneSoon = time.Second
)

// ---- The thread of the views

var thread struct {
	once    sync.Once
	id      atomic.Uint32
	gate    windows.HWND // only gets messages
	mu      sync.Mutex
	waiting []func()
	shells  map[windows.HWND]*shell // only used on the thread
}

// later starts the thread the first time. It stays until the program ends.
func later(do func()) {
	thread.once.Do(func() {
		there := make(chan struct{})
		go loop(there)
		<-there
	})
	thread.mu.Lock()
	thread.waiting = append(thread.waiting, do)
	thread.mu.Unlock()
	postMessage.Call(uintptr(thread.gate), wmLater, 0, 0)
}

type arrived struct {
	window  windows.HWND
	number  uint32
	w, l    uintptr
	time    uint32
	x, y    int32
	private uint32
}

func loop(there chan struct{}) {
	runtime.LockOSThread()
	threadDPI.Call(perMonitor)
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED) // WebView2 needs that
	thread.id.Store(windows.GetCurrentThreadId())
	thread.shells = map[windows.HWND]*shell{}
	module, _, _ := moduleOf.Call(0)
	arrow, _, _ := loadCursor.Call(0, 32512)
	class := struct {
		size, style                        uint32
		does                               uintptr
		classExtra, windowExtra            int32
		instance, icon, cursor, background uintptr
		menu, name                         *uint16
		small                              uintptr
	}{does: windows.NewCallback(does), instance: module, cursor: arrow, name: className}
	class.size = uint32(unsafe.Sizeof(class))
	registerClass.Call(uintptr(unsafe.Pointer(&class)))
	gate, _, _ := createWindow.Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, onlyForMessages, 0, module, 0)
	thread.gate = windows.HWND(gate)
	close(there)
	var m arrived
	for {
		if got, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(got) <= 0 {
			return
		}
		translate.Call(uintptr(unsafe.Pointer(&m)))
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// does is what a window does with a message.
func does(window windows.HWND, number uint32, w, l uintptr) uintptr {
	s := thread.shells[window]
	switch {
	case window == thread.gate && number == wmLater:
		thread.mu.Lock()
		all := thread.waiting
		thread.waiting = nil
		thread.mu.Unlock()
		for _, do := range all {
			do()
		}
		return 0
	case s == nil:
	case number == wmActivate && w&0xffff == 0:
		s.h.left()
	case number == wmActivate:
		s.focus()
		return 0
	case number == wmClose:
		s.h.close()
		return 0
	case number == wmSize:
		s.fill()
	case number == wmMove:
		if s.controller != nil {
			s.controller.call(controllerMoved)
		}
	case number == wmLeast && s.in == Apart && s.controller != nil: // it has the smallest size in it, as the fourth of its pairs
		scale := s.scale()
		least := [2]int32{int32(float64(Least.W) * scale), int32(float64(Least.H) * scale)}
		copyMemory.Call(l+3*8, uintptr(unsafe.Pointer(&least)), 8)
		return 0
	case number == wmDPI && s.in == Apart: // with where Windows would have it on a screen with another scale, so that it stays as large as it was
		var r windows.Rect
		copyMemory.Call(uintptr(unsafe.Pointer(&r)), l, 16)
		s.set(0, Rect{int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top)}, placeSameOrder|placeSameFocus)
		return 0
	case number == wmDPI, number == wmDisplay:
		s.h.moved()
		return 0
	case number == wmSettings: // also when Windows gets dark or light
		s.color()
		s.h.moved()
	}
	result, _, _ := defaultDoes.Call(uintptr(window), uintptr(number), w, l)
	return result
}

// ---- One window with its web view

type shell struct {
	h          hears
	in         Which
	folder     string
	window     windows.HWND
	controller *object // ICoreWebView2Controller4
	page       *object // ICoreWebView2
	loaded     bool    // the page itself, which is the only thing that is ever loaded
	ended      bool
}

func open(c Config, in Which, html string, h hears) (view, error) {
	if c.Folder == "" {
		return nil, errors.New("the web view has no folder")
	}
	if err := os.MkdirAll(c.Folder, 0o700); err != nil {
		return nil, err
	}
	module, _, _ := moduleOf.Call(0)
	named, err := windows.UTF16PtrFromString(Titles[in])
	if err != nil {
		return nil, err
	}
	made, _, err := createWindow.Call(wsNotInTaskbar, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(named)), wsPopup|wsClips, 0, 0, 400, 400, 0, 0, module, 0)
	if made == 0 {
		return nil, fmt.Errorf("there is no window: %w", err)
	}
	s := &shell{h: h, in: in, folder: c.Folder, window: windows.HWND(made)}
	thread.shells[s.window] = s
	if file, err := windows.UTF16PtrFromString(c.Icon); err == nil && c.Icon != "" && in == Apart {
		for which, size := range []uintptr{16, 32} { // for the title and for the taskbar
			icon, _, _ := loadImage.Call(0, uintptr(unsafe.Pointer(file)), imageIcon, size, size, imageFromFile)
			if icon != 0 {
				sendMessage.Call(made, wmIcon, uintptr(which), icon)
			}
		}
	}
	err = create(c.Folder, func(result uintptr, environment *object) {
		if s.ended {
			return
		}
		err := failed(result)
		if err == nil {
			err = s.start(environment, html)
		}
		if err != nil {
			h.failed(err)
		}
	})
	if err != nil {
		s.end()
		return nil, err
	}
	return s, nil
}

// start makes the web view, which keeps nothing.
func (s *shell) start(environment *object, html string) error {
	newer, err := environment.as(isEnvironment)
	if err != nil {
		return err
	}
	defer newer.release()
	private, err := newer.get(environmentControllerOptions)
	if err != nil {
		return err
	}
	defer private.release()
	if err := private.call(optionsPutInPrivate, 1); err != nil {
		return err
	}
	return newer.call(environmentController, uintptr(s.window), uintptr(unsafe.Pointer(private)), on(onController, func(result uintptr, controller *object) {
		err := failed(result)
		if s.ended {
			if err == nil {
				controller.call(controllerClose)
			}
			return
		}
		if err == nil {
			err = s.fit(controller, html)
		}
		if err != nil {
			s.h.failed(err)
		}
	}))
}

// fit sets everything about the web view, and shows the page in it.
func (s *shell) fit(controller *object, html string) (err error) {
	if s.controller, err = controller.as(isController); err != nil {
		controller.call(controllerClose)
		return err
	}
	if s.page, err = s.controller.get(controllerWebView); err != nil {
		return err
	}
	first, err := s.page.get(webViewSettings)
	if err != nil {
		return err
	}
	defer first.release()
	settings, err := first.as(isSettings)
	if err != nil {
		return err
	}
	defer settings.release()
	for number, to := range switches {
		if err := settings.call(number, to); err != nil {
			return err
		}
	}
	var token int64
	hear := func(of *object, number int, id windows.GUID, do func(uintptr, *object)) {
		if err == nil {
			err = of.call(number, on(id, do), uintptr(unsafe.Pointer(&token)))
		}
	}
	hear(s.page, webViewSaid, onSaid, func(_ uintptr, message *object) {
		text, err := said(message)
		if err != nil {
			s.h.failed(err)
			return
		}
		s.h.said(text)
	})
	// After the page, nothing is ever loaded: no link, no form and nothing that was dropped on it
	hear(s.page, webViewNavigation, onNavigation, func(_ uintptr, navigation *object) {
		if s.loaded {
			navigation.call(navigationPutCancel, 1)
		}
		s.loaded = true
	})
	hear(s.page, webViewFrameNavigation, onNavigation, func(_ uintptr, navigation *object) { navigation.call(navigationPutCancel, 1) })
	hear(s.page, webViewNewWindow, onNewWindow, func(_ uintptr, asked *object) { asked.call(newWindowPutHandled, 1) })
	hear(s.page, webViewFailed, onFailed, func(_ uintptr, what *object) {
		var kind int32
		if err := what.call(failedKind, uintptr(unsafe.Pointer(&kind))); err != nil || kind == browserEnded || kind == pageEnded {
			s.h.failed(errors.New("the web view ended"))
		}
	})
	hear(s.controller, controllerScaleChanged, onScaleChanged, func(uintptr, *object) { s.h.moved() })
	if err != nil {
		return err
	}
	if err := s.controller.call(controllerPutDrop, 0); err != nil {
		return err
	}
	s.color()
	s.fill()
	text, err := windows.UTF16PtrFromString(html)
	if err != nil {
		return err
	}
	return s.page.call(webViewShow, uintptr(unsafe.Pointer(text)))
}

func (s *shell) run(script string) {
	text, err := windows.UTF16PtrFromString(script)
	if err == nil {
		err = s.page.call(webViewRun, uintptr(unsafe.Pointer(text)), 0)
	}
	if err != nil {
		s.h.failed(err)
	}
}

// focus gives the keyboard to the page.
func (s *shell) focus() {
	if s.controller != nil {
		s.controller.call(controllerMoveFocus, 0)
	}
}

// fill makes the web view as large as the window.
func (s *shell) fill() {
	if s.controller == nil {
		return
	}
	var r windows.Rect
	clientRect.Call(uintptr(s.window), uintptr(unsafe.Pointer(&r)))
	// A RECT has 16 bytes. The way that these are given to a function is not the same on each processor
	if runtime.GOARCH == "arm64" {
		s.controller.call(controllerPutBounds, uintptr(uint32(r.Left))|uintptr(uint32(r.Top))<<32, uintptr(uint32(r.Right))|uintptr(uint32(r.Bottom))<<32)
	} else {
		s.controller.call(controllerPutBounds, uintptr(unsafe.Pointer(&r)))
	}
}

// color is that of the frame, and of the window until the page is there. The page follows Windows by itself.
func (s *shell) color() {
	dark, is := isDark(), int32(0)
	color := uintptr(0xffffffff) // from the end: alpha, red, green and blue
	if dark {
		color, is = 0x241a15ff, 1 // as --card of the page
	}
	windows.DwmSetWindowAttribute(s.window, darkTitle, unsafe.Pointer(&is), 4)
	if s.controller != nil {
		s.controller.call(controllerPutColor, color)
	}
}

// isDark says that programs are dark. The taskbar can be different.
func isDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

// scale is how many pixels of the screen one of the page has. The size of texts that is set in Windows is part of it.
func (s *shell) scale() float64 {
	scale := 1.0
	if s.controller.call(controllerScale, uintptr(unsafe.Pointer(&scale))) != nil || scale <= 0 {
		return 1
	}
	return scale
}

func (s *shell) place(o Open, size Size, first bool) {
	style, extended := uintptr(wsPopup|wsClips), uintptr(wsNotInTaskbar)
	switch {
	case s.in == Apart:
		style, extended = wsApart|wsClips, wsInTaskbar
		if first && (s.is(isMinimized) || s.is(isMaximized)) { // it was closed like that
			showWindow.Call(uintptr(s.window), showRestored)
		}
	case o.At == nil:
		style, extended = wsFramed|wsClips, wsInTaskbar
	}
	at, which := Point{}, uintptr(primaryMonitor)
	if o.At != nil {
		at, which = *o.At, nearestMonitor
	}
	monitor, _, _ := monitorAt.Call(uintptr(uint32(at.X))|uintptr(uint32(at.Y))<<32, which)
	if s.in == Apart { // it comes back on the screen where it was, so that its scale stays the same: nothing places it again when that is another one
		monitor, _, _ = monitorOf.Call(uintptr(s.window), primaryMonitor)
	}
	info := struct {
		size       uint32
		all, there windows.Rect
		flags      uint32
	}{}
	info.size = uint32(unsafe.Sizeof(info))
	monitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info)))
	free := Rect{int(info.there.Left), int(info.there.Top), int(info.there.Right - info.there.Left), int(info.there.Bottom - info.there.Top)}
	if first {
		setLong.Call(uintptr(s.window), gwStyle, style)
		setLong.Call(uintptr(s.window), gwExtended, extended)
		// Its scale is that of the screen that it is on, so it goes there first. When the web view hears of another scale only later, it says so
		s.set(0, Rect{X: free.X, Y: free.Y}, placeSameSize|placeSameOrder|placeSameFocus|placeNewFrame)
	}
	scale := s.scale()
	pixels := func(of int) int { return int(math.Ceil(float64(of)*scale - 0.001)) }
	outer := windows.Rect{Right: int32(pixels(size.W)), Bottom: int32(pixels(size.H))}
	if o.At == nil {
		dpi, _, _ := dpiOf.Call(uintptr(s.window))
		adjustRect.Call(uintptr(unsafe.Pointer(&outer)), style, 0, extended, dpi)
	}
	r := Place(o.At, Size{int(outer.Right - outer.Left), int(outer.Bottom - outer.Top)}, free, pixels(Gap))
	switch {
	case !first:
		s.set(0, r, placeSameOrder|placeSameFocus)
	case o.At != nil:
		s.controller.call(controllerPutVisible, 1)
		s.set(placeAlwaysTop, r, placeShow)
		foreground.Call(uintptr(s.window))
		s.focus()
	default: // a question that comes by itself is in front, but must not get what someone types elsewhere
		s.controller.call(controllerPutVisible, 1)
		s.set(placeAlwaysTop, r, placeShow|placeSameFocus)
		s.set(placeNotAlways, r, placeSameFocus)
		if o.Front { // the person opened it. Where Windows doesn't allow that, it is in front without the keyboard
			foreground.Call(uintptr(s.window))
			s.focus()
		}
	}
}

func (s *shell) set(order uintptr, r Rect, how uintptr) {
	setPlace.Call(uintptr(s.window), order, uintptr(r.X), uintptr(r.Y), uintptr(r.W), uintptr(r.H), how)
}

func (s *shell) is(what *windows.LazyProc) bool {
	yes, _, _ := what.Call(uintptr(s.window))
	return yes != 0
}

func (s *shell) front() {
	if s.is(isMinimized) {
		showWindow.Call(uintptr(s.window), showRestored)
	}
	s.set(placeTop, Rect{}, placeSameSize|placeSamePlace)
	foreground.Call(uintptr(s.window))
	s.focus()
}

func (s *shell) hide() {
	showWindow.Call(uintptr(s.window), 0)
	s.controller.call(controllerPutVisible, 0)
}

// end also waits for the browser to end, because its folder can't be deleted before that. Both windows have the same one, so only the last does that.
func (s *shell) end() {
	s.ended = true
	var browser windows.Handle
	if s.page != nil {
		var process uint32
		s.page.call(webViewProcess, uintptr(unsafe.Pointer(&process)))
		browser, _ = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, process)
		s.page.release()
	}
	if s.controller != nil {
		s.controller.call(controllerClose)
		s.controller.release()
	}
	s.page, s.controller = nil, nil
	delete(thread.shells, s.window)
	destroyWindow.Call(uintptr(s.window))
	if len(thread.shells) > 0 {
		if browser != 0 {
			windows.CloseHandle(browser)
		}
		return
	}
	if browser != 0 {
		if ended, _ := windows.WaitForSingleObject(browser, browserEndsIn); ended != windows.WAIT_OBJECT_0 {
			windows.TerminateProcess(browser, 1) // it is only that of this folder
			windows.WaitForSingleObject(browser, 500)
		}
		windows.CloseHandle(browser)
	}
	for until := time.Now().Add(folderIsGoneSoon); os.RemoveAll(s.folder) != nil && time.Now().Before(until); {
		time.Sleep(50 * time.Millisecond)
	}
}
