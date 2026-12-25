//go:build (linux || freebsd || openbsd || netbsd) && !android

package systray

import (
	"github.com/godbus/dbus/v5"
	"github.com/oknormal/cloudready-outpost/internal/systray/internal/generated/notifier"
)

type leftRightNotifierItem struct {
}

func newLeftRightNotifierItem() notifier.StatusNotifierItemer {
	return &leftRightNotifierItem{}
}

func (i *leftRightNotifierItem) Activate(x, y int32) *dbus.Error {
	return tapped(tappedLeft, x, y)
}

func (i *leftRightNotifierItem) ContextMenu(x, y int32) *dbus.Error {
	return tapped(tappedRight, x, y)
}

func (i *leftRightNotifierItem) SecondaryActivate(x, y int32) *dbus.Error {
	return tapped(tappedRight, x, y)
}

func tapped(otherwise func(), x, y int32) *dbus.Error {
	instance.lock.Lock()
	f := instance.pressed
	instance.lock.Unlock()
	switch {
	case f != nil:
		f(int(x), int(y))
	case otherwise != nil:
		otherwise()
	default:
		return &dbus.ErrMsgUnknownMethod
	}
	return nil
}

func (i *leftRightNotifierItem) ProvideXdgActivationToken(token string) *dbus.Error {
	instance.lock.Lock()
	defer instance.lock.Unlock()
	instance.token = token
	return nil
}

func (i *leftRightNotifierItem) Scroll(_ int32, _ string) *dbus.Error {
	return &dbus.ErrMsgUnknownMethod
}
