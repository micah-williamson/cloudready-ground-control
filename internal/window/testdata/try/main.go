// Try stands in for Outpost: an icon and the window, with a state that is made up. It is for looking at the window on a desktop, and starts nothing else.
//
//	try <outpost-window> <example>
//	try <example>
//
// The first one is for Linux, where the window is a program of its own.
// What is pressed in the windows is printed. On its input it takes: the name of another example, "open" for the window without the icon, and "open settings".
// Settings in the small window opens them too.
package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/oknormal/cloudready-outpost/internal/systray"
	"github.com/oknormal/cloudready-outpost/internal/window"
	"github.com/oknormal/cloudready-outpost/internal/window/example"
)

func main() {
	examples := map[string]example.Example{}
	for _, e := range example.All() {
		examples[e.Name] = e
	}
	program, name := "", ""
	switch {
	case runtime.GOOS == "linux" && len(os.Args) == 3:
		program, name = os.Args[1], os.Args[2]
	case runtime.GOOS != "linux" && len(os.Args) == 2:
		name = os.Args[1]
	default:
		fmt.Fprintln(os.Stderr, "usage: try <outpost-window> <example> on Linux, and try <example> on macOS and Windows")
		os.Exit(2)
	}
	program, err := filepath.Abs(program)
	now, known := examples[name]
	if err != nil || !known {
		fmt.Fprintln(os.Stderr, "there is no", name, err)
		os.Exit(2)
	}
	version := "0.2.0-dev"
	if v := os.Getenv("TRY_VERSION"); v != "" {
		version = v
	}
	var w *window.Window
	settings := func() {
		fmt.Println("open settings", w.Open(window.Open{Settings: true, Front: true}))
		w.Close(window.Small)
	}
	w = window.New(window.Config{
		Program: program, Version: version, Times: window.Usual, Environment: os.Environ, Folder: filepath.Join(os.TempDir(), "outpost-window-try"),
		Act: func(in window.Which, a window.Action) {
			fmt.Printf("act %q %+v\n", in, a)
			switch a.Do {
			case window.Quit:
				systray.Quit()
			case window.OpenSettings:
				go settings()
			}
		},
		Shown: func(in window.Which, open bool) { fmt.Printf("shown %q %v\n", in, open) },
		Lost:  func(error) { systray.SetOnPressed(nil); fmt.Println("lost") },
		Log:   func(format string, values ...any) { fmt.Printf("log "+format+"\n", values...) },
	})
	w.Show(now.State)
	systray.SetTitle("CloudReady Outpost")
	systray.Run(func() {
		systray.SetIcon(icon())
		systray.AddMenuItem("The menu", "")
		if w.Try() == nil {
			systray.SetOnPressed(func(x, y int) {
				o := window.Open{Front: true, Ask: now.Open.Ask}
				o.At, o.Toggle = &window.Point{X: x, Y: y}, true
				go func() { fmt.Println("open", x, y, w.Open(o)) }()
			})
		}
		fmt.Println("ready")
		go func() {
			lines := bufio.NewScanner(os.Stdin)
			for lines.Scan() {
				switch e, known := examples[lines.Text()]; {
				case known:
					now = e
					w.Show(e.State)
				case lines.Text() == "open":
					fmt.Println("open", w.Open(now.Open))
				case lines.Text() == "open settings":
					settings()
				default:
					fmt.Println("there is no", lines.Text())
				}
			}
			systray.Quit()
		}()
	}, nil)
	w.End()
}
