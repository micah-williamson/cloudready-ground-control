// Try stands in for Outpost: an icon and the window, with a state that is made up. It is for looking at the window on a desktop, and starts nothing else.
//
//	try <outpost-window> <example>
//
// What is pressed in the window is printed. On its input it takes: the name of another example, "open" for the window without the icon, and "try".
package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"

	"github.com/oknormal/cloudready-outpost/internal/systray"
	"github.com/oknormal/cloudready-outpost/internal/window"
	"github.com/oknormal/cloudready-outpost/internal/window/example"
)

func main() {
	examples := map[string]example.Example{}
	for _, e := range example.All() {
		examples[e.Name] = e
	}
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: try <outpost-window> <example>")
		os.Exit(2)
	}
	program, err := filepath.Abs(os.Args[1])
	now, known := examples[os.Args[2]]
	if err != nil || !known {
		fmt.Fprintln(os.Stderr, "there is no", os.Args[2], err)
		os.Exit(2)
	}
	version := "0.2.0-dev"
	if v := os.Getenv("TRY_VERSION"); v != "" {
		version = v
	}
	w := window.New(window.Config{
		Program: program, Version: version, Times: window.Usual, Environment: os.Environ,
		Act: func(a window.Action) {
			fmt.Printf("act %+v\n", a)
			if a.Do == window.Quit {
				systray.Quit()
			}
		},
		Shown: func(open bool) { fmt.Println("shown", open) },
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
				o := now.Open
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
				default:
					fmt.Println("there is no", lines.Text())
				}
			}
			systray.Quit()
		}()
	}, w.End)
}
