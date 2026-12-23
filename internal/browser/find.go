package browser

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The browsers that can be guarded. All of them are made from Chromium, so the same arguments work. Only places that need an administrator to change
// are in here: an agent can't put another program there.
var places = map[string][]string{
	"linux": {
		"/opt/google/chrome/chrome",
		"/usr/lib/chromium/chromium", "/usr/lib64/chromium/chromium", "/usr/lib64/chromium-browser/chromium-browser", "/usr/lib/chromium-browser/chromium-browser",
		"/opt/microsoft/msedge/msedge", "/opt/brave.com/brave/brave", "/opt/brave-bin/brave", "/opt/google/chrome-beta/chrome",
	},
	"darwin": {
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
	},
}

// Where Snap and Flatpak have theirs. Those have a sandbox of their own that can't be put in another one.
var packaged = []string{
	"/snap/bin/chromium", "/snap/bin/brave", "/var/lib/flatpak/app/com.google.Chrome", "/var/lib/flatpak/app/org.chromium.Chromium",
	"/var/lib/flatpak/app/com.brave.Browser", "/var/lib/flatpak/app/com.microsoft.Edge", "~/.local/share/flatpak/app/com.google.Chrome",
	"~/.local/share/flatpak/app/org.chromium.Chromium", "~/.local/share/flatpak/app/com.brave.Browser", "~/.local/share/flatpak/app/com.microsoft.Edge",
}

const wanted = "It needs Google Chrome, Chromium, Microsoft Edge or Brave"

// find gives a browser that can be guarded. There is no other way to show the page.
func find(system string, there func(string) bool) (string, error) {
	for _, p := range places[system] {
		if there(p) {
			return p, nil
		}
	}
	home, _ := os.UserHomeDir()
	for _, p := range packaged {
		if rest, ok := strings.CutPrefix(p, "~"); ok {
			p = filepath.Join(home, rest)
		}
		if system == "linux" && there(p) {
			return "", Problem("the browser on this computer is from Snap or Flatpak, which can't run in the sandbox of Ground Control. " + wanted + " from the packages of the system or the website of the browser")
		}
	}
	return "", Problem("there is no browser for it. " + wanted)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return !errors.Is(err, fs.ErrNotExist) && err == nil
}
