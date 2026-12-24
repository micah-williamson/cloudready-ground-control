# The icon in the taskbar

A copy of [fyne.io/systray](https://github.com/fyne-io/systray) v1.12.2, with its [license](LICENSE), Apache 2.0. It is a copy because a few things had to be different, and `go install` refuses a module with a `replace`.

What was changed:

| File | |
| --- | --- |
| All | The import paths. Without cgo, the package is left out on a Mac |
| `systray.go` | A click isn't lost while the one before is still handled |
| `systray_unix.go` | The path on D-Bus is below `/org/ayatana/NotificationItem/`. Otherwise a left click does nothing on Cinnamon |
| | The colours of half transparent pixels |
| | The icon isn't changed while it is being sent |
| | A desktop that goes away doesn't end the program |
| | It listens for a tray before it looks for one, so that none is missed that comes at that moment |
| | `SetOnPressed`: a click passes on its place instead of opening the menu. The icon then has the path `/StatusNotifierItem` and no menu, because Cinnamon doesn't pass on a click below the other path |
| `systray_menu_unix.go` | The menu and its version are only read under their locks |
| `systray_notifier_unix.go` | The place of a click is passed on |
| `systray_windows.go` | The files of the icons are deleted from the temp folder as soon as Windows has read them |
| | Without a window, the loop ends instead of waiting for ever |

Entries can only be added at the end of a menu. So `internal/menu` always has the same ones, and hides what isn't there.
