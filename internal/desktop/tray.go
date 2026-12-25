//go:build !darwin || cgo

package desktop

import (
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/apps"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/menu"
	"github.com/oknormal/cloudready-outpost/internal/systray"
	"github.com/oknormal/cloudready-outpost/internal/view"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

// Show has the icon there until over is closed. Without a desktop it only waits. It has to be called by main, because a Mac only takes that thread.
func (d *Desktop) Show(over <-chan struct{}, c *control.Control, quit func()) {
	if !ready(over) {
		return
	}
	if runtime.GOOS == "linux" {
		systray.SetTitle(name) // before Run, which takes the id of the icon from it
	}
	t := &tray{c: c, desktop: d, pressed: make(chan struct{}, 1)}
	t.hands = view.Hands{Control: c, Quit: quit, Where: "in the menu",
		Browse: func(address string) error { return open(address, c.Log) }}
	systray.SetOnOpen(t.opened)
	ended := make(chan struct{})
	systray.Run(func() {
		t.update()
		go t.stay(over, ended)
		go func() {
			defer close(ended)
			t.window(over)
		}()
	}, nil)
	<-over
	<-ended
}

// window has a click on the icon open the window from when it is sure that it can, until it can't any more. Until then and after that there is the menu.
func (t *tray) window(over <-chan struct{}) {
	for screen() == nil { // Outpost can start before the desktop
		select {
		case <-over:
			return
		case <-time.After(10 * time.Second):
		}
	}
	var tried chan<- error
	for t.has(over, tried) {
		select {
		case tried = <-t.desktop.again():
		case <-over:
			return
		}
	}
}

// around are the variables for the window on Linux, or nil when there is no screen.
func (d *Desktop) around() []string {
	all := screen()
	if all == nil {
		return nil
	}
	return append(slices.Clone(all), window.Icon+"="+filepath.Join(filepath.Dir(d.Folder), apps.IconFile))
}

// has is while there is a window: until over is closed, or until the window can't open any more, which it says. tried hears whether it could.
func (t *tray) has(over <-chan struct{}, tried chan<- error) (lost bool) {
	p := &panel{hands: t.hands, lost: make(chan struct{}), tells: quietly()}
	p.hands.Where = "in the window"
	p.prompt.told, p.prompt.look = t.c.Told, func() view.State { return view.Of(t.c.Look()) }
	w := window.New(window.Config{
		Program: window.Beside(t.desktop.Program), Version: t.desktop.Version, Folder: t.desktop.Folder, Times: window.Usual, Environment: t.desktop.around, Act: p.act, Shown: p.shown, Log: t.c.Log,
		Lost: func(error) {
			t.desktop.works(nil)
			iconDoes(nil)
			close(p.lost)
			t.again()
		},
	})
	defer w.End()
	p.window = w
	p.show(view.Of(t.c.Look()))
	err := w.Try()
	if err == nil {
		t.desktop.works(p)
		iconDoes(p.pressed)
		select {
		case <-p.lost: // just now
			t.desktop.works(nil)
			iconDoes(nil)
		default:
		}
		t.again()
	}
	if tried != nil {
		tried <- err
	}
	if err != nil {
		return true
	}
	select {
	case <-over:
		return false
	case <-p.lost:
		return true
	}
}

// tray is the icon while it is there.
type tray struct {
	c       *control.Control
	desktop *Desktop
	hands   view.Hands
	pressed chan struct{} // the menu opened or closed, or something was pressed in it
	later   <-chan time.Time
	changed <-chan struct{}
	menu    []*entry
	link    link.Status
	look    look
	drawn   bool
	tooltip string

	mu    sync.Mutex
	open  bool // the menu is on the screen
	since time.Time
}

// entry is one in the menu of the system. Only the goroutine that updates it changes what is on the screen.
type entry struct {
	key   string
	item  *systray.MenuItem
	items []*entry

	mu    sync.Mutex
	shown menu.Item
}

// stay keeps the icon as Outpost is. It goes after the window, which needs the main thread of a Mac for its end.
func (t *tray) stay(over, ended <-chan struct{}) {
	for {
		select {
		case <-over:
			<-ended
			systray.Quit()
			return
		case <-t.changed:
		case <-t.pressed:
		case <-t.later:
		}
		t.update()
	}
}

func (t *tray) again() {
	select {
	case t.pressed <- struct{}{}:
	default:
	}
}

func (t *tray) update() {
	t.changed = t.c.Watch()
	s := t.c.Look()
	s.Link = menu.Steady(t.link, s.Link)
	t.link = s.Link
	v := view.Of(s)
	left := t.still()
	if t.later = nil; left > 0 {
		t.later = time.After(left)
	}
	if p, _ := t.desktop.inWindow(); p != nil {
		p.show(v)
	}
	systray.Together(func() { t.menu = t.show(nil, t.menu, menu.Of(v), left > 0) })
	if now := (look{agents: v.Agents, away: s.Link.State != link.Connected, light: light()}); !t.drawn || now != t.look {
		t.look, t.drawn = now, true
		setIcon(now)
	}
	if now := name + " on " + menu.Head(v); now != t.tooltip {
		t.tooltip = now
		systray.SetTooltip(now)
	}
}

const (
	// longestOpen is for how long the entries of an open menu stay in their places. Not every desktop says when it closes. Cinnamon only says when it opens,
	// so there a new entry can come this much later. It has to: when a menu grows while it is open, GTK shows it with an arrow to scroll, and the program
	// that has the icons of Cinnamon can crash.
	longestOpen = 15 * time.Second
	// afterwards is how much longer they stay when it closed: what was pressed in it can come after that.
	afterwards = time.Second / 2
)

// opened is told by the system. It has to come back at once.
func (t *tray) opened(open bool) {
	t.mu.Lock()
	t.open, t.since = open, time.Now()
	t.mu.Unlock()
	t.again()
}

// still says for how long the entries have to stay in their places, so that nothing else comes under the mouse.
func (t *tray) still() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open {
		return longestOpen - time.Since(t.since)
	}
	return afterwards - time.Since(t.since)
}

func setIcon(l look) {
	switch runtime.GOOS {
	case "windows":
		systray.SetIcon(l.ico())
	case "darwin": // the number is beside it
		p := l.template(36)
		systray.SetTemplateIcon(p, p)
		number := ""
		if l.agents > 0 {
			number = strconv.Itoa(l.agents)
		}
		systray.SetTitle(number)
	default:
		systray.SetIcon(l.png(48))
	}
}

// show makes the entries on the screen into these. An entry stays for as long as there is one with its key, so what is pressed always means what was
// shown. With `still`, all keep their places, and only the words are new.
func (t *tray) show(above *systray.MenuItem, all []*entry, items []menu.Item, still bool) []*entry {
	if still {
		for _, e := range all {
			if i := slices.IndexFunc(items, func(item menu.Item) bool { return item.Key == e.key }); i >= 0 {
				e.update(items[i])
				e.items = t.show(e.item, e.items, items[i].Items, true)
			}
		}
		return all
	}
	var before, now []string
	known := map[string]*entry{}
	for _, e := range all {
		before, known[e.key] = append(before, e.key), e
	}
	for _, item := range items {
		now = append(now, item.Key)
	}
	stay := menu.Stay(before, now)
	for _, e := range all {
		if !stay[e.key] {
			e.item.Remove()
		}
	}
	made := make([]*entry, len(items))
	var next *systray.MenuItem
	for i, item := range slices.Backward(items) {
		e := known[item.Key]
		if stay[item.Key] {
			e.update(item)
		} else {
			e = &entry{key: item.Key, shown: item}
			e.item = systray.Insert(above, next, systray.Entry{Title: label(runtime.GOOS, item.Text), Separator: item.Line, Disabled: item.Gray})
		}
		e.items = t.show(e.item, e.items, item.Items, false)
		if !stay[item.Key] && !item.Line && len(item.Items) == 0 {
			go t.listen(e)
		}
		made[i], next = e, e.item
	}
	return made
}

// update changes what is different.
func (e *entry) update(item menu.Item) {
	e.mu.Lock()
	before := e.shown
	e.shown = item
	e.mu.Unlock()
	if item.Text != before.Text {
		e.item.SetTitle(label(runtime.GOOS, item.Text))
	}
	if item.Gray != before.Gray {
		if item.Gray {
			e.item.Disable()
		} else {
			e.item.Enable()
		}
	}
}

// listen does what the entry says, until it is taken away.
func (t *tray) listen(e *entry) {
	for range e.item.ClickedCh {
		e.mu.Lock()
		press, off := e.shown.Press, e.shown.Gray
		e.mu.Unlock()
		if press.Do == menu.OpenWindow {
			go t.openWindow(token())
		} else if !off && press.Do != "" {
			t.hands.Do(press) // a failure is in the log, and the menu goes on with what counts
		}
		t.again()
	}
}

// openWindow does the same as Outpost among the apps, also where the window couldn't open so far. When it still can't, it says what is missing.
func (t *tray) openWindow(token string) {
	if err := t.desktop.Front(token); err != nil {
		t.c.Log("The window was opened in the menu, but %v", err)
		t.desktop.Tell("Outpost can’t open", err.Error())
	}
}

// label writes a text so that no character of it counts as the mark for a key on this system.
func label(system, text string) string {
	switch system {
	case "linux":
		return strings.ReplaceAll(text, "_", "__")
	case "windows":
		return strings.ReplaceAll(text, "&", "&&")
	}
	return text
}
