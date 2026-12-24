//go:build linux

package systray

import (
	"bufio"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type icons chan string

func (i icons) RegisterStatusNotifierItem(path string, sender dbus.Sender) *dbus.Error {
	i <- string(sender) + " " + path
	return nil
}

var iconWasThere bool

// The icon has a menu, or passes on where it was pressed. A desktop sees that as two different icons, one after the other.
func TestSetOnPressed(t *testing.T) {
	if iconWasThere {
		t.Skip("a program can show its icon only once, and this one did")
	}
	program, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon isn't installed, and this test needs a bus of its own")
	}
	command := exec.Command(program, "--session", "--nofork", "--print-address", "--address=unix:path="+filepath.Join(t.TempDir(), "bus"))
	out, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Skipf("dbus-daemon doesn't start here: %v", err)
	}
	defer func() { command.Process.Kill(); command.Wait() }()
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skipf("dbus-daemon doesn't start here: %v", err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const watcher, item = "org.kde.StatusNotifierWatcher", "org.kde.StatusNotifierItem"
	came := make(icons, 100)
	if err := c.Export(came, "/StatusNotifierWatcher", watcher); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RequestName(watcher, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}

	iconWasThere = true
	ready, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		Run(func() { SetIcon(nil); AddMenuItem("The menu", ""); close(ready) }, nil)
	}()
	<-ready
	// next gives the icon that comes, and checks how a click on it works.
	next := func(path, menu string, only bool) dbus.BusObject {
		t.Helper()
		select {
		case icon := <-came:
			sender, at, _ := strings.Cut(icon, " ")
			if at != path {
				t.Fatalf("the icon is at %s", at)
			}
			o := c.Object(sender, dbus.ObjectPath(at))
			if got, err := o.GetProperty(item + ".Menu"); err != nil || fmt.Sprint(got.Value()) != menu {
				t.Error(got, err)
			}
			if got, err := o.GetProperty(item + ".ItemIsMenu"); err != nil || got.Value() != only {
				t.Error(got, err)
			}
			return o
		case <-time.After(10 * time.Second):
			t.Fatal("the icon never came")
		}
		return nil
	}
	old := next(menuItemPath, menuPath, true)
	if old.Call(item+".Activate", 0, int32(1), int32(2)).Err == nil {
		t.Error("an icon with a menu took a click")
	}

	pressed := make(chan [2]int, 10)
	SetOnPressed(func(x, y int) { pressed <- [2]int{x, y} })
	icon := next(itemPath, noMenu, false)
	for i, how := range []string{"Activate", "ContextMenu", "SecondaryActivate"} {
		if err := icon.Call(item+"."+how, 0, int32(-40+i), int32(760)).Err; err != nil {
			t.Fatal(err)
		}
		if got := <-pressed; got != [2]int{-40 + i, 760} {
			t.Errorf("%s: %v", how, got)
		}
	}
	if old.Call(item+".Activate", 0, int32(1), int32(2)).Err == nil {
		t.Error("the icon from before is still there")
	}
	SetOnPressed(func(x, y int) { pressed <- [2]int{0, 0} }) // the same icon does something else
	if err := icon.Call(item+".Activate", 0, int32(1), int32(2)).Err; err != nil || <-pressed != [2]int{0, 0} {
		t.Error(err)
	}
	SetOnPressed(nil)
	next(menuItemPath, menuPath, true)

	// With SetOnActivated it keeps its menu, and a press on the icon itself is passed on too. GNOME asks only once whether that works, so it is a new icon then
	SetOnActivated(func(x, y int) { pressed <- [2]int{x, y} })
	icon = next(menuItemPath, menuPath, false)
	if err := icon.Call(item+".ProvideXdgActivationToken", 0, "token-1").Err; err != nil {
		t.Fatal(err)
	}
	if err := icon.Call(item+".Activate", 0, int32(3), int32(4)).Err; err != nil || <-pressed != [2]int{3, 4} {
		t.Error(err)
	}
	if first, second := Token(), Token(); first != "token-1" || second != "" { // each opens one window
		t.Errorf("%q, %q", first, second)
	}
	SetOnActivated(nil)
	next(menuItemPath, menuPath, true)

	// All at the same time, and what came last counts
	var all sync.WaitGroup
	for range 5 {
		all.Go(func() { SetOnPressed(func(int, int) {}) })
		all.Go(func() { SetOnPressed(nil) })
		all.Go(func() { SetTitle("Outpost"); SetIcon([]byte{1}) })
	}
	all.Wait()
	SetOnPressed(nil)
	SetOnPressed(func(int, int) {})
	SetOnPressed(nil)
	time.Sleep(200 * time.Millisecond)
	for len(came) > 1 {
		<-came
	}
	next(menuItemPath, menuPath, true)
	Quit()
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("it didn't quit")
	}
}
