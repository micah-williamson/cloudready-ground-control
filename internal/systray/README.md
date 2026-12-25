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
| | `SetOnActivated` is that for GNOME, where the icon keeps its menu and a double click is passed on. The icon comes anew then, because the extension of GNOME only tries once whether an icon takes a double click |
| | `Token` gives what a desktop with Wayland says before a click (`ProvideXdgActivationToken`), so that a window can come to the front. It is in `systray_notifier_unix.go` and in the generated file too |
| `systray_menu_unix.go` | The menu and its version are only read under their locks |
| | KDE hears which entries have a submenu, so that it knows what is in them before they open. Otherwise they open beside the screen |
| `systray_notifier_unix.go` | The place of a click is passed on |
| | What is in a new entry follows a moment after the entry. Otherwise its submenu stays blank on Cinnamon, and not only in the first menu |
| All `systray*` | `Insert` adds an entry before another one, also a line, and `Remove` takes it away for good. `Together` makes several changes that a desktop on Linux hears about at once |
| | `SetOnOpen` hears when the menu opens and closes, where the system says that, and `SaysClosed` whether it does |
| | `Words` changes entries while the menu is open. A desktop on Linux isn't told that the layout is another one then |
| `systray_windows.go` | The files of the icons are deleted from the temp folder as soon as Windows has read them |
| | `SetOnPressed`, with the place that `Shell_NotifyIconGetRect` gives |
| | Without a window, the loop ends instead of waiting for ever |
| `systray_darwin.*` | `SetOnPressed`, with the place of the button in the menu bar |

On Linux, the entries of a menu shouldn't change while it is open: GTK shows it with an arrow to scroll, and `xapp-sn-watcher`, which has the icons of Cinnamon, crashed once after that. Cinnamon only says when a menu opens, and not when it closes. GNOME says both, and also asks for the menu when it only finds the icon. It makes each entry with a submenu anew when it hears of another layout, and an open submenu closes with that. `internal/desktop/tray.go` takes care of that.
