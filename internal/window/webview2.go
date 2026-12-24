//go:build windows

package window

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The few parts of WebView2 that are used here. They are COM objects, whose functions are called by their number, in the order of WebView2.h of the
// SDK 1.0.4443.33. Microsoft never changes that order: what is new gets a new interface, which begins with all functions of the one before.
//
// The SDK has a WebView2Loader.dll, which finds the WebView2 Runtime and calls one function of it. create does the same, so no file of others is part
// of Outpost.
const (
	// All of them
	comQuery   = 0
	comAdd     = 1
	comRelease = 2

	// ICoreWebView2Environment10
	environmentControllerOptions = 20
	environmentController        = 21

	optionsPutInPrivate = 6 // ICoreWebView2ControllerOptions

	// ICoreWebView2Controller4
	controllerPutVisible   = 4
	controllerPutBounds    = 6
	controllerMoveFocus    = 12
	controllerMoved        = 23
	controllerClose        = 24
	controllerWebView      = 25
	controllerPutColor     = 27
	controllerScale        = 28
	controllerScaleChanged = 32
	controllerPutDrop      = 37

	// ICoreWebView2
	webViewSettings        = 3
	webViewShow            = 6
	webViewNavigation      = 7
	webViewFrameNavigation = 17
	webViewFailed          = 25
	webViewRun             = 29
	webViewSaid            = 34
	webViewProcess         = 37
	webViewNewWindow       = 44

	navigationPutCancel = 8 // ICoreWebView2NavigationStartingEventArgs
	newWindowPutHandled = 6 // ICoreWebView2NewWindowRequestedEventArgs
	messageText         = 5 // ICoreWebView2WebMessageReceivedEventArgs
	failedKind          = 3 // ICoreWebView2ProcessFailedEventArgs

	// Its kinds: the browser itself, and what shows the page. WebView2 starts all others again by itself, such as the one for the graphics card
	browserEnded = 0
	pageEnded    = 1
)

// switches are those of ICoreWebView2Settings8, with what they are set to. All that the page doesn't need is off.
var switches = map[int]uintptr{
	4:  1, // IsScriptEnabled
	6:  1, // IsWebMessageEnabled
	8:  0, // AreDefaultScriptDialogsEnabled
	10: 0, // IsStatusBarEnabled
	12: 0, // AreDevToolsEnabled
	14: 0, // AreDefaultContextMenusEnabled
	16: 0, // AreHostObjectsAllowed
	18: 0, // IsZoomControlEnabled
	20: 0, // IsBuiltInErrorPageEnabled
	24: 0, // AreBrowserAcceleratorKeysEnabled, such as F5, Ctrl+P and F12
	26: 0, // IsPasswordAutosaveEnabled
	28: 0, // IsGeneralAutofillEnabled
	30: 0, // IsPinchZoomEnabled
	32: 0, // IsSwipeNavigationEnabled
	36: 0, // IsReputationCheckingRequired, which would ask Microsoft about addresses
}

var (
	isEnvironment = guid("{ee0eb9df-6f12-46ce-b53f-3f47b9c928e0}") // ICoreWebView2Environment10
	isController  = guid("{97d418d5-a426-4e49-a151-e1a10f327d9e}") // ICoreWebView2Controller4
	isSettings    = guid("{9e6b0e8f-86ad-4e81-8147-a9b5edb68650}") // ICoreWebView2Settings8

	isUnknown = guid("{00000000-0000-0000-c000-000000000046}")
	isOptions = guid("{2fde08a8-1e9a-4766-8c05-95a9ceb9d1c5}") // ICoreWebView2EnvironmentOptions

	onEnvironment  = guid("{4e8a3389-c9d8-4bd2-b6b5-124fee6cc14d}")
	onController   = guid("{6c4819f3-c9b7-4260-8127-c9f5bde7f68c}")
	onScaleChanged = guid("{9c98c8b1-ac53-427e-a345-3049b5524bbe}")
	onFailed       = guid("{79e0aea4-990b-42d9-aa1d-0fcc2e5bc7f1}")
	onSaid         = guid("{57213f19-00e6-49fa-8e07-898ea01ecbd2}")
	onNavigation   = guid("{9adbe429-f36d-432b-9ddc-f8881fbd76e3}")
	onNewWindow    = guid("{d4c185fe-c81c-4989-97af-2d3fa7ab5651}")
)

func guid(text string) windows.GUID {
	id, err := windows.GUIDFromString(text)
	if err != nil {
		panic(err)
	}
	return id
}

// object is any COM object of WebView2.
type object struct{ functions *[100]uintptr }

// call calls a function by its number. A pointer to something in Go can be given as uintptr(unsafe.Pointer(…)), as with syscall.Syscall.
//
//go:uintptrescapes
func (o *object) call(number int, values ...uintptr) error {
	all := append(make([]uintptr, 0, 8), uintptr(unsafe.Pointer(o)))
	result, _, _ := syscall.SyscallN(o.functions[number], append(all, values...)...)
	return failed(result)
}

// failed takes an HRESULT, which has 32 bits.
func failed(result uintptr) error {
	if int32(result) < 0 {
		return fmt.Errorf("WebView2 says 0x%x: %w", uint32(result), syscall.Errno(uint32(result)))
	}
	return nil
}

// as gives a newer interface of the same object. An older WebView2 Runtime doesn't have it.
func (o *object) as(id windows.GUID) (*object, error) {
	var is *object
	err := o.call(comQuery, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&is)))
	return is, err
}

// get calls a function that gives another object.
func (o *object) get(number int) (*object, error) {
	var is *object
	err := o.call(number, uintptr(unsafe.Pointer(&is)))
	return is, err
}

func (o *object) release() { syscall.SyscallN(o.functions[comRelease], uintptr(unsafe.Pointer(o))) }

// handler is an object of ours, which WebView2 calls when something happened. All of them have one function with two values.
type handler struct {
	functions *[4]uintptr
	id        windows.GUID
	do        func(first uintptr, second *object)
}

// WebView2 can still have a handler after everything was closed, so none is ever given back. There are a few for each start of the web view.
var handlers []*handler

func on(id windows.GUID, do func(uintptr, *object)) uintptr {
	h := &handler{functions: &handlerFunctions, id: id, do: do}
	handlers = append(handlers, h)
	return uintptr(unsafe.Pointer(h))
}

const (
	comFine        = 0
	comNoInterface = 0x80004002
)

var (
	comStays = windows.NewCallback(func(*object) uintptr { return 1 }) // nobody counts who has one of ours

	handlerFunctions = [4]uintptr{
		// What is in the memory of others stays a number for Go: before it writes a pointer, its garbage collector can look at what was there before
		windows.NewCallback(func(h *handler, id *windows.GUID, is *uintptr) uintptr {
			if *id != isUnknown && *id != h.id {
				*is = 0
				return comNoInterface
			}
			*is = uintptr(unsafe.Pointer(h))
			return comFine
		}), comStays, comStays,
		windows.NewCallback(func(h *handler, first uintptr, second *object) uintptr { h.do(first, second); return comFine }),
	}

	// options is the only ICoreWebView2EnvironmentOptions. Each value has a function to get it and one to set it, which is never called.
	options          = &struct{ functions *[11]uintptr }{&optionsFunctions}
	optionsFunctions = [11]uintptr{
		windows.NewCallback(func(o uintptr, id *windows.GUID, is *uintptr) uintptr {
			if *id != isUnknown && *id != isOptions {
				*is = 0
				return comNoInterface
			}
			*is = o
			return comFine
		}), comStays, comStays,
		text(arguments), comStays,
		text(""), comStays, // the language is that of Windows
		text(version), comStays,
		windows.NewCallback(func(_ uintptr, no *int32) uintptr { *no = 0; return comFine }), comStays, // no login of Windows for websites
	}
)

const (
	// arguments are for the browser. It has no name of any server, so nothing in it can reach the internet, not even what it does by itself.
	arguments = `--host-resolver-rules="MAP * ~NOTFOUND" --disable-background-networking --disable-component-update --disable-domain-reliability --no-pings`
	// version is the oldest WebView2 Runtime that has all of this. Those of Windows 11 update themselves.
	version = "112.0.1722.34"
)

// text gives a function that says a text. Whoever asks takes the memory of it.
func text(is string) uintptr {
	words, err := windows.UTF16PtrFromString(is)
	if err != nil {
		panic(err)
	}
	return windows.NewCallback(func(_ uintptr, to **uint16) uintptr {
		result, _, _ := copyText.Call(uintptr(unsafe.Pointer(words)), uintptr(unsafe.Pointer(to)))
		return result
	})
}

var copyText = windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHStrDupW")

// said gives the text of a message of the page.
func said(message *object) (string, error) {
	var words *uint16
	if err := message.call(messageText, uintptr(unsafe.Pointer(&words))); err != nil {
		return "", err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(words))
	return windows.UTF16PtrToString(words), nil
}

var errNoWebView = errors.New("the WebView2 Runtime isn't installed")

// find gives the library of the WebView2 Runtime. It is there for all people of the computer, or only for this one.
func find() (string, error) {
	folder := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	for _, of := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(of, `Software\Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`, registry.QUERY_VALUE|registry.WOW64_32KEY)
		if err != nil {
			continue
		}
		place, _, err := k.GetStringValue("EBWebView")
		k.Close()
		if err != nil || !filepath.IsAbs(place) {
			continue
		}
		library := filepath.Join(place, "EBWebView", folder, "EmbeddedBrowserWebView.dll")
		if _, err := os.Stat(library); err == nil {
			return library, nil
		}
	}
	return "", errNoWebView
}

// create starts WebView2 with this folder for its data, and calls do with the ICoreWebView2Environment.
func create(folder string, do func(result uintptr, environment *object)) error {
	library, err := find()
	if err != nil {
		return err
	}
	// These can open a port for the developer tools, or change what WebView2 does. When they are there without a value, it also doesn't look for the
	// same in the registry
	for _, name := range []string{"ADDITIONAL_BROWSER_ARGUMENTS", "BROWSER_EXECUTABLE_FOLDER", "PIPE_FOR_SCRIPT_DEBUGGER", "USER_DATA_FOLDER", "WAIT_FOR_SCRIPT_DEBUGGER"} {
		os.Setenv("WEBVIEW2_"+name, "")
	}
	os.Setenv("WEBVIEW2_RELEASE_CHANNEL_PREFERENCE", "0")
	handle, err := windows.LoadLibraryEx(library, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	if err != nil {
		return err
	}
	function, err := windows.GetProcAddress(handle, "CreateWebViewEnvironmentWithOptionsInternal")
	if err != nil {
		return err
	}
	place, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return err
	}
	const checkRunning, installed = 1, 0
	result, _, _ := syscall.SyscallN(function, checkRunning, installed, uintptr(unsafe.Pointer(place)), uintptr(unsafe.Pointer(options)), on(onEnvironment, do))
	runtime.KeepAlive(place)
	return failed(result)
}
