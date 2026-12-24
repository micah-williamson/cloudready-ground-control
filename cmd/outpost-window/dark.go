//go:build linux

package main

import (
	"strings"
	"unsafe"

	"github.com/godbus/dbus/v5"
)

// What the desktop portal says about light and dark.
const (
	noPreference = uint32(0)
	preferDark   = uint32(1)
	preferLight  = uint32(2)
)

// Types of GObject, which are the same everywhere.
const (
	typeBool   = 5 << 2
	typeString = 16 << 2
)

// follow makes the page light or dark as the desktop is, also while it is open. WebKitGTK only looks at one setting of GTK, which most desktops don't
// change, so this sets it.
func (f *frame) follow() {
	settings := gtkSettings()
	var was, on, off gValue
	gValueInit(unsafe.Pointer(&was), typeBool)
	gGet(settings, "gtk-application-prefer-dark-theme", unsafe.Pointer(&was))
	own := gValueBool(unsafe.Pointer(&was)) // from the settings of the person for all programs
	gValueInit(unsafe.Pointer(&on), typeBool)
	gValueSetBool(unsafe.Pointer(&on), true)
	gValueInit(unsafe.Pointer(&off), typeBool)

	says := noPreference
	apply := func() {
		var theme gValue
		gValueInit(unsafe.Pointer(&theme), typeString)
		gGet(settings, "gtk-theme-name", unsafe.Pointer(&theme))
		if isDark(says, gValueText(unsafe.Pointer(&theme)), own) {
			gSet(settings, "gtk-application-prefer-dark-theme", unsafe.Pointer(&on))
			viewBackground(f.view, unsafe.Pointer(&[4]float64{0x15 / 255.0, 0x1a / 255.0, 0x24 / 255.0, 1})) // as --card of the page
		} else {
			gSet(settings, "gtk-application-prefer-dark-theme", unsafe.Pointer(&off))
			viewBackground(f.view, unsafe.Pointer(&[4]float64{1, 1, 1, 1}))
		}
	}
	f.on(settings, "notify::gtk-theme-name", func(_, _ uintptr) uintptr { apply(); return 0 })
	apply()
	go portal(func(now uint32) { later(func() { says = now; apply() }) })
}

// isDark takes what the desktop says, and where it says nothing, the name of its theme.
func isDark(says uint32, theme string, own bool) bool {
	switch says {
	case preferDark:
		return true
	case preferLight:
		return false
	}
	return own || strings.Contains(strings.ToLower(theme), "dark")
}

// portal calls said with what the desktop portal says about light and dark, now and at each change. Not every desktop has one.
func portal(said func(uint32)) {
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer c.Close()
	const name, path, settings, space, key = "org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings",
		"org.freedesktop.appearance", "color-scheme"
	if err := c.AddMatchSignal(dbus.WithMatchSender(name), dbus.WithMatchInterface(settings), dbus.WithMatchMember("SettingChanged"),
		dbus.WithMatchObjectPath(path), dbus.WithMatchArg(0, space), dbus.WithMatchArg(1, key)); err != nil {
		return
	}
	signals := make(chan *dbus.Signal, 16)
	c.Signal(signals)
	var now dbus.Variant
	if c.Object(name, path).Call(settings+".Read", 0, space, key).Store(&now) == nil {
		if value, ok := plain(now).(uint32); ok {
			said(value)
		}
	}
	for s := range signals {
		if len(s.Body) == 3 && s.Name == settings+".SettingChanged" {
			if value, ok := plain(s.Body[2]).(uint32); ok {
				said(value)
			}
		}
	}
}

// plain gives what is in a variant, also when that is a variant again, as Read has it.
func plain(value any) any {
	for {
		v, ok := value.(dbus.Variant)
		if !ok {
			return value
		}
		value = v.Value()
	}
}
