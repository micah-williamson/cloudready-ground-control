//go:build !darwin || cgo

package desktop

import (
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/oknormal/cloudready-ground-control/internal/control"
	"github.com/oknormal/cloudready-ground-control/internal/link"
	"github.com/oknormal/cloudready-ground-control/internal/menu"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
	"github.com/oknormal/cloudready-ground-control/internal/systray"
)

// Show has the icon there until over is closed. Without a desktop it only waits. It has to be called by main, because a Mac only takes that thread.
func (Desktop) Show(over <-chan struct{}, c *control.Control, quit func()) {
	if !ready(over) {
		return
	}
	if runtime.GOOS == "linux" {
		systray.SetTitle(name) // before Run, which takes the id of the icon from it
	}
	t := &tray{c: c, quit: quit, pressed: make(chan struct{}, 1)}
	systray.Run(func() {
		t.update()
		go t.stay(over)
	}, nil)
	<-over
}

// tray is the icon while it is there.
type tray struct {
	c       *control.Control
	quit    func()
	pressed chan struct{} // an entry was pressed, so its check mark can be another one on the screen
	changed <-chan struct{}
	menu    []*entry
	link    link.Status
	look    look
	drawn   bool
	tooltip string
}

// entry is one in the menu of the system. Only the goroutine that updates it changes what is on the screen.
type entry struct {
	item  *systray.MenuItem // nil for a line
	items []*entry

	mu      sync.Mutex
	shown   menu.Item
	pressed bool
}

func (t *tray) stay(over <-chan struct{}) {
	for {
		select {
		case <-over:
			systray.Quit()
			return
		case <-t.changed:
		case <-t.pressed:
		}
		t.update()
	}
}

func (t *tray) update() {
	t.changed = t.c.Watch()
	s := t.c.Look()
	s.Link = menu.Steady(t.link, s.Link)
	t.link = s.Link
	items := menu.Of(s)
	if t.menu == nil {
		t.menu = t.add(nil, items)
	} else {
		show(t.menu, items)
	}
	agents, _ := menu.Agents(s)
	if now := (look{agents: agents, away: s.Link.State != link.Connected, light: light()}); !t.drawn || now != t.look {
		t.look, t.drawn = now, true
		setIcon(now)
	}
	if now := name + ": " + menu.Head(s); now != t.tooltip {
		t.tooltip = now
		systray.SetTooltip(now)
	}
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

// add makes the entries. There are always the same ones, so this happens once.
func (t *tray) add(above *systray.MenuItem, items []menu.Item) []*entry {
	var all []*entry
	for _, item := range items {
		e := &entry{shown: item}
		all = append(all, e)
		switch {
		case item.Line && above == nil:
			systray.AddSeparator()
		case item.Line:
			above.AddSeparator()
		case item.Choice: // Linux needs to know from the start that it can have a check mark
			e.item = above.AddSubMenuItemCheckbox(label(item.Text), "", item.Chosen)
			if item.Chosen {
				e.item.Check()
			}
		case above == nil:
			e.item = systray.AddMenuItem(label(item.Text), "")
		default:
			e.item = above.AddSubMenuItem(label(item.Text), "")
		}
		if e.item == nil {
			continue
		}
		e.items = t.add(e.item, item.Items)
		if item.Gray {
			e.item.Disable()
		}
		if item.Hidden {
			e.item.Hide()
		}
		if len(item.Items) == 0 {
			go t.listen(e)
		}
	}
	return all
}

// show changes what is different.
func show(all []*entry, items []menu.Item) {
	for i, e := range all {
		if e.item == nil {
			continue
		}
		item := items[i]
		e.mu.Lock()
		before, pressed := e.shown, e.pressed
		if item.Hidden { // what else it was is still on the screen when it comes back
			e.shown.Hidden, e.shown.Press = true, menu.Press{}
		} else {
			e.shown = item
		}
		e.pressed = false
		e.mu.Unlock()
		if item.Hidden {
			if !before.Hidden {
				e.item.Hide()
			}
			continue
		}
		if item.Text != before.Text {
			e.item.SetTitle(label(item.Text))
		}
		if item.Gray != before.Gray {
			if item.Gray {
				e.item.Disable()
			} else {
				e.item.Enable()
			}
		}
		if item.Choice && (item.Chosen != before.Chosen || pressed) {
			if item.Chosen {
				e.item.Check()
			} else {
				e.item.Uncheck()
			}
		}
		if before.Hidden {
			e.item.Show()
		}
		show(e.items, item.Items)
	}
}

func (t *tray) listen(e *entry) {
	for range e.item.ClickedCh {
		e.mu.Lock()
		press, off := e.shown.Press, e.shown.Gray || e.shown.Hidden
		e.pressed = true
		e.mu.Unlock()
		if !off {
			t.press(press)
		}
		select {
		case t.pressed <- struct{}{}:
		default:
		}
	}
}

func (t *tray) press(p menu.Press) {
	browser := func(address string) error { return open(address, t.c.Log) }
	switch p.Do {
	case menu.OpenChat:
		if err := browser(menu.Address(t.c.Look().Settings.Server, p.Chat)); err != nil {
			t.c.Log("Chat %s couldn't be opened in the browser: %v", p.Chat, err)
		}
	case menu.ChooseFolder:
		t.c.ChooseFolder(Desktop{}.ChooseFolder)
	case menu.AskAgain:
		t.c.AskAgain(p.Start)
	case menu.OpenPage:
		t.c.OpenPage(p.Start)
	case menu.AddSite: // a failure is in the log
		t.c.AddWebsite(p.Site)
	case menu.Set: // a failure is in the log, and the menu goes on showing what counts
		t.c.Change("--"+p.Flag+" "+p.Value+", in the menu", func(s *settings.Settings) error { return menu.Change(s, p) })
	case menu.StopAll:
		t.c.Log("Stopping all agents, from the menu")
		t.c.StopAll()
	case menu.LogIn:
		t.c.LogIn(browser)
	case menu.LogOut:
		t.c.LogOut(browser)
	case menu.Quit:
		t.quit()
	}
}

// label writes a text so that no character of it counts as the mark for a key.
func label(text string) string {
	switch runtime.GOOS {
	case "linux":
		return strings.ReplaceAll(text, "_", "__")
	case "windows":
		return strings.ReplaceAll(text, "&", "&&")
	}
	return text
}
