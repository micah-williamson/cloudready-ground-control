//go:build linux

package desktop

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/oknormal/cloudready-outpost/internal/apps"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/systray"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

var errNoBus = errors.New("nobody is logged in to a desktop (there is no session bus)")

func reachable() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}
	_, err := os.Stat(fmt.Sprintf("/run/user/%d/bus", os.Getuid()))
	return err == nil
}

// bus connects to the session bus. Without the check, the library would start one of its own.
func bus() (*dbus.Conn, error) {
	if !reachable() {
		return nil, errNoBus
	}
	return dbus.ConnectSessionBus()
}

// ready waits for a session bus. When a tray comes later than that, the icon goes there by itself.
func ready(over <-chan struct{}) bool {
	for {
		if c, err := bus(); err == nil {
			c.Close()
			return true
		}
		select {
		case <-over:
			return false
		case <-time.After(10 * time.Second):
		}
	}
}

func missing() string {
	c, err := bus()
	if err != nil {
		return err.Error()
	}
	defer c.Close()
	ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	const watcher = "org.kde.StatusNotifierWatcher"
	var there bool
	if err := c.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, watcher).Store(&there); err != nil {
		return err.Error()
	}
	if !there {
		if owned(c, "org.gnome.Shell") {
			return "GNOME only shows tray icons with the extension \"AppIndicator and KStatusNotifierItem Support\". Everything else works without it, and “CloudReady Outpost” among your apps opens its window"
		}
		return "this desktop shows no tray icons. Everything else works without them"
	}
	var shown dbus.Variant
	err = c.Object(watcher, "/StatusNotifierWatcher").CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, watcher,
		"IsStatusNotifierHostRegistered").Store(&shown)
	if err != nil {
		return err.Error()
	}
	if yes, _ := shown.Value().(bool); !yes {
		return "nothing on this desktop shows tray icons now"
	}
	return ""
}

// iconDoes says what a press on the icon does.
func iconDoes(f func(x, y int)) {
	if f != nil && gnome() {
		systray.SetOnActivated(f)
	} else {
		systray.SetOnPressed(f)
	}
}

func token() string { return systray.Token() }

// gnome says whether this is the desktop. A service doesn't always have the variable that names it.
func gnome() bool {
	c, err := bus()
	if err != nil {
		return false
	}
	defer c.Close()
	return owned(c, "org.gnome.Shell")
}

func owned(c *dbus.Conn, name string) (there bool) {
	ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	c.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, name).Store(&there)
	return there
}

func light() bool { return false } // Linux doesn't say what colour the panel has. Most are dark

func question(ctx context.Context, q ask.Question, opens func(token string)) (ask.Answer, error) {
	answer, err := notification(ctx, q, opens)
	if err == nil || ctx.Err() != nil {
		return answer, err
	}
	answer, second := zenity(ctx, q)
	if second != nil {
		return ask.None, errors.Join(err, second)
	}
	return answer, nil
}

// notification asks with buttons on a notification. It doesn't take the keyboard, so nobody who is typing answers it by accident. With opens, a press beside
// the buttons does that, and it is no answer.
func notification(ctx context.Context, q ask.Question, opens func(token string)) (ask.Answer, error) {
	c, err := bus()
	if err != nil {
		return ask.None, err
	}
	defer c.Close()
	const service, path = "org.freedesktop.Notifications", "/org/freedesktop/Notifications"
	server := c.Object(service, path)
	first, done := context.WithTimeout(ctx, 10*time.Second)
	defer done()
	var can []string
	if err := server.CallWithContext(first, service+".GetCapabilities", 0).Store(&can); err != nil {
		return ask.None, err
	}
	buttons, text := false, q.Text
	for _, one := range can {
		buttons = buttons || one == "actions"
		if one == "body-markup" {
			text = html.EscapeString(q.Text)
		}
	}
	if !buttons {
		return ask.None, errors.New("notifications have no buttons on this desktop")
	}
	var owner string // any program can send a signal, and only this one's count
	if err := c.BusObject().CallWithContext(first, "org.freedesktop.DBus.GetNameOwner", 0, service).Store(&owner); err != nil {
		return ask.None, err
	}
	if err := c.AddMatchSignal(dbus.WithMatchSender(owner), dbus.WithMatchInterface(service), dbus.WithMatchObjectPath(path)); err != nil {
		return ask.None, err
	}
	signals := make(chan *dbus.Signal, 16)
	c.Signal(signals)
	const critical = byte(2) // stays until it is answered
	if ctx.Err() != nil {
		return ask.None, nil
	}
	buttonsOf := []string{"yes", q.Yes, "no", q.No}
	if q.Other != "" {
		buttonsOf = []string{"yes", q.Yes, "other", q.Other, "no", q.No}
	}
	if opens != nil {
		buttonsOf = append(buttonsOf, "default", "Open") // desktops have no button for this one
	}
	// Only with its id can it be taken away again, so this waits for that also when the question is over meanwhile
	shows, shown := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer shown()
	var id uint32
	err = server.CallWithContext(shows, service+".Notify", 0, name, uint32(0), "dialog-question", q.Title, text,
		buttonsOf, map[string]dbus.Variant{"urgency": dbus.MakeVariant(critical), "desktop-entry": dbus.MakeVariant(apps.ID)}, int32(0)).Store(&id)
	if err != nil {
		return ask.None, err
	}
	token := ""
	for {
		select {
		case <-ctx.Done():
			last, done := context.WithTimeout(context.Background(), 2*time.Second)
			defer done()
			server.CallWithContext(last, service+".CloseNotification", 0, id)
			return ask.None, nil
		case s, more := <-signals:
			if !more {
				return ask.None, nil // the desktop went away, and the question with it
			}
			if s.Sender != owner || len(s.Body) < 2 || s.Body[0] != id {
				continue
			}
			switch s.Name {
			case service + ".ActivationToken": // comes before the press that it is for
				token, _ = s.Body[1].(string)
			case service + ".ActionInvoked":
				switch s.Body[1] {
				case "default":
					if opens != nil {
						opens(token)
					}
					return ask.None, nil
				case "yes":
					return ask.Yes, nil
				case "no":
					return ask.No, nil
				case "other":
					return ask.Other, nil
				}
			case service + ".NotificationClosed":
				return ask.None, nil
			}
		}
	}
}

// zenity is a small dialog, for desktops whose notifications have no buttons.
func zenity(ctx context.Context, q ask.Question) (ask.Answer, error) {
	program, err := exec.LookPath("zenity")
	if err != nil {
		return ask.None, err
	}
	here := screen()
	if here == nil {
		return ask.None, errors.New("there is no screen for a dialog")
	}
	arguments := []string{"--question", "--no-markup", "--default-cancel", "--title=" + name, "--text=" + q.Title + "\n\n" + q.Text,
		"--ok-label=" + q.Yes, "--cancel-label=" + q.No}
	if q.Other != "" {
		arguments = append(arguments, "--extra-button="+q.Other)
	}
	command := exec.CommandContext(ctx, program, arguments...)
	command.Env = here
	var pressed strings.Builder // only the extra button is said here. It ends with 1 too
	command.Stdout = &pressed
	var failed strings.Builder
	command.Stderr = &failed
	err = command.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return ask.None, nil
	case err == nil:
		return ask.Yes, nil
	case strings.Contains(failed.String(), "cannot open display"): // also ends with 1
		return ask.None, errors.New("the screen can't be reached")
	case errors.As(err, &exit) && exit.ExitCode() == 1 && q.Other != "" && strings.TrimSpace(pressed.String()) == q.Other:
		return ask.Other, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return ask.No, nil // also when it was closed: it doesn't say which
	}
	return ask.None, err
}

// chooseFolder asks with the folder dialog of zenity or kdialog. Without them, a notification says how to change the folder instead.
func chooseFolder(ctx context.Context, prompt, from string) (string, error) {
	chosen, asked := dialogs(ctx,
		[]string{"zenity", "--file-selection", "--directory", "--title=" + prompt, "--filename=" + from + "/"},
		[]string{"kdialog", "--title", prompt, "--getexistingdirectory", from},
	)
	if asked || ctx.Err() != nil {
		return chosen, nil
	}
	return "", tell(ctx, prompt, "Run in a terminal: outpost connect, or: outpost folders")
}

// chooseLimit does the same for the agent limit.
func chooseLimit(ctx context.Context, now int, choices []int) (int, error) {
	usual := []string{"kdialog", "--title", limitTitle, "--default", strconv.Itoa(now), "--combobox", limitText}
	for _, n := range choices {
		usual = append(usual, strconv.Itoa(n))
	}
	chosen, asked := dialogs(ctx,
		[]string{"zenity", "--scale", "--title=" + limitTitle, "--text=" + limitText, "--min-value=1", "--max-value=" + strconv.Itoa(slices.Max(choices)),
			"--value=" + strconv.Itoa(now), "--step=1", "--width=420"},
		usual,
	)
	switch {
	case chosen != "":
		return strconv.Atoi(strings.TrimSpace(chosen))
	case asked || ctx.Err() != nil:
		return 0, nil
	}
	return 0, tell(ctx, fmt.Sprintf("Agent limit: %d", now), "To change it, press the icon of Outpost, then “Agent limit”. Or run: outpost limit 10")
}

// dialogs shows the first of these that works, and gives what it printed. That is nothing when it was closed. `asked` says that one was there.
func dialogs(ctx context.Context, all ...[]string) (said string, asked bool) {
	here := screen()
	if here == nil {
		return "", false
	}
	for _, dialog := range all {
		program, err := exec.LookPath(dialog[0])
		if err != nil {
			continue
		}
		command := exec.CommandContext(ctx, program, dialog[1:]...)
		command.Env = here
		var failed strings.Builder
		command.Stderr = &failed
		out, err := command.Output()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return strings.TrimSuffix(string(out), "\n"), true
		case ctx.Err() != nil:
			return "", false
		case errors.As(err, &exit) && exit.ExitCode() == 1 && !strings.Contains(failed.String(), "cannot open display"):
			return "", true // it was closed
		}
	}
	return "", false
}

// message is a dialog with one button, or a notification where nothing shows those.
func message(ctx context.Context, title, text string) error {
	if _, asked := dialogs(ctx,
		[]string{"zenity", "--error", "--no-markup", "--width=460", "--title=" + name, "--text=" + title + "\n\n" + text},
		[]string{"kdialog", "--title", name, "--error", title + "\n\n" + text},
	); asked || ctx.Err() != nil {
		return nil
	}
	return tell(ctx, title, text)
}

// lacks says what isn't installed, from why the window didn't start, and how to get it. It gives nothing when it is something else.
func lacks(why string) (p sandbox.Problem) {
	switch {
	case strings.Contains(why, "libwebkit2gtk-4.1.so") || strings.Contains(why, "libgtk-3.so"):
		release, _ := os.ReadFile("/etc/os-release")
		p.What, p.Fix = "WebKitGTK 4.1 is missing, which the window of Outpost needs", getWebKit(string(release))
	case strings.Contains(why, window.Program+": no such file"):
		p.What = "The file outpost-window is missing. It belongs beside outpost, and comes from the same release. Install both again"
	}
	return p
}

// getWebKit gives the command for the package that the window needs, where that is known.
func getWebKit(release string) string {
	install := sandbox.Installer(release)
	for _, one := range [][2]string{{"apt", "libwebkit2gtk-4.1-0"}, {"dnf", "webkit2gtk4.1"}, {"pacman", "webkit2gtk-4.1"}} {
		if strings.Contains(install, one[0]) {
			return install + " " + one[1]
		}
	}
	return ""
}

// WindowProblems says what the window lacks on this computer. That needs no screen.
func (d *Desktop) WindowProblems() []sandbox.Problem {
	ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	said, err := exec.CommandContext(ctx, window.Beside(d.Program), "check").CombinedOutput()
	if err == nil {
		return nil
	}
	why := err.Error() + " " + strings.TrimSpace(string(said))
	p := lacks(why)
	if p.What == "" {
		p.What = "The window doesn’t start: " + why
	}
	return []sandbox.Problem{p}
}

// tell shows a notification without buttons.
func tell(ctx context.Context, title, text string) error {
	c, err := bus()
	if err != nil {
		return err
	}
	defer c.Close()
	ctx, done := context.WithTimeout(ctx, 10*time.Second)
	defer done()
	const service, path = "org.freedesktop.Notifications", "/org/freedesktop/Notifications"
	var can []string
	if err := c.Object(service, path).CallWithContext(ctx, service+".GetCapabilities", 0).Store(&can); err != nil {
		return err
	}
	if slices.Contains(can, "body-markup") {
		text = html.EscapeString(text)
	}
	return c.Object(service, path).CallWithContext(ctx, service+".Notify", 0, name, uint32(0), "dialog-information", title, text,
		[]string{}, map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant(apps.ID)}, int32(-1)).Err
}

// screen gives the variables for a program that shows something, or nil when there is no screen. Outpost can have started before the desktop,
// and then only systemd knows them.
func screen() []string {
	if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		return os.Environ()
	}
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	said, err := exec.CommandContext(ctx, "systemctl", "--user", "show-environment").Output()
	if err != nil {
		return nil
	}
	return desktopOf(string(said), os.Environ())
}

// desktopOf adds what a program needs to reach the screen, from what systemd said.
func desktopOf(said string, environment []string) []string {
	found := false
	for line := range strings.Lines(said) {
		line = strings.TrimSpace(line)
		switch key, value, _ := strings.Cut(line, "="); key {
		case "DISPLAY", "WAYLAND_DISPLAY":
			found = found || value != ""
			environment = append(environment, line)
		case "XAUTHORITY", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "DESKTOP_SESSION", "DBUS_SESSION_BUS_ADDRESS":
			environment = append(environment, line)
		}
	}
	if !found {
		return nil
	}
	return environment
}

// open shows an address in the browser of the person. When Outpost is a service, a browser that starts here would belong to it, and systemd
// would end it together with Outpost. So it gets a place of its own.
func open(address string, log func(string, ...any)) error {
	here := screen()
	if here == nil {
		return errors.New("there is no screen")
	}
	arguments := []string{"xdg-open", address}
	if run, err := exec.LookPath("systemd-run"); err == nil && os.Getenv("INVOCATION_ID") != "" {
		arguments = append([]string{run, "--user", "--scope", "--quiet", "--collect", "--"}, arguments...)
	}
	command := exec.Command(arguments[0], arguments[1:]...)
	command.Env, command.Dir = here, "/"
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { // it can take as long as the browser is open
		if err := command.Wait(); err != nil {
			log("Opening the browser: %v", err)
		}
	}()
	return nil
}
