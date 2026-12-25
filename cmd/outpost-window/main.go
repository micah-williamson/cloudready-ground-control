//go:build linux

// Outpost-window is the window of Outpost on Linux. Outpost starts it and talks to it through its input and output, see internal/window. It is a program
// of its own because a web view needs shared libraries, and with those the sandbox of Outpost refuses to run. It decides nothing: what is pressed in it
// is only passed on.
//

package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/oknormal/cloudready-outpost/internal/window"
)

// version is set by the build of a release.
var version = "0.2.0-dev"

func main() {
	runtime.LockOSThread() // GTK only works on this thread
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	do := run
	if len(os.Args) == 2 && os.Args[1] == "check" {
		do = load // whether everything is installed that it needs
	}
	if err := do(); err != nil {
		fmt.Fprintln(os.Stderr, "outpost-window:", err)
		os.Exit(1)
	}
}

func run() error {
	// WebKit has variables that open a port for its developer tools, or change what it does. None of them count here
	for _, one := range os.Environ() {
		if name, _, _ := strings.Cut(one, "="); strings.HasPrefix(name, "WEBKIT_") || strings.HasPrefix(name, "JSC_") {
			os.Unsetenv(name)
		}
	}
	// Libraries write to the output too, such as messages of GLib. What Outpost reads has only what is written here
	said, err := syscall.Dup(1)
	if err == nil {
		err = syscall.Dup3(2, 1, 0)
	}
	if err != nil {
		return err
	}
	syscall.CloseOnExec(said)
	out := os.NewFile(uintptr(said), "outpost")
	if err := load(); err != nil {
		return err
	}
	f, err := newFrame(func(e window.Event) {
		if err := window.Write(out, e); err != nil {
			os.Exit(1) // Outpost is gone
		}
	})
	if err != nil {
		return err
	}
	go func() {
		err := window.Read(os.Stdin, func(o window.Order) { later(func() { f.do(o) }) })
		later(func() { f.failed = err; gMainQuit() }) // Outpost ended, or said something wrong
	}()
	gMain()
	return f.failed
}
