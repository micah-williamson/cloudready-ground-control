package browser

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
)

// Problems says what a window lacks on this computer, besides what the sandbox of agents does: that one needs the same from bubblewrap and AppArmor,
// since both have a box in a box. screen has the variables of the screen, if there is one now.
func Problems(screen []string) []sandbox.Problem {
	release, _ := os.ReadFile("/etc/os-release")
	_, err := exec.LookPath("xauth")
	return lacks(screen, string(release), runtime.GOARCH, exists, err == nil)
}

func lacks(screen []string, release, arch string, there func(string) bool, xauth bool) (list []sandbox.Problem) {
	install := sandbox.Installer(release)
	if _, err := find("linux", there); err != nil {
		list = append(list, sandbox.Problem{What: capital(err.Error()), Fix: getBrowser(release, install, arch)})
	}
	if !xauth && value(screen, "WAYLAND_DISPLAY") == "" && value(screen, "DISPLAY") != "" {
		p := sandbox.Problem{What: "xauth missing, which gives the window its own access to the screen"}
		if install != "" {
			name := "xauth"
			if strings.Contains(install, "dnf") {
				name = "xorg-x11-xauth"
			} else if strings.Contains(install, "pacman") {
				name = "xorg-xauth"
			}
			p.Fix = install + " " + name
		}
		list = append(list, p)
	}
	return list
}

// getBrowser gives the command for a browser. The package chromium of Ubuntu is the one from Snap, so there it is Google Chrome.
func getBrowser(release, install, arch string) string {
	id, like := "", ""
	for line := range strings.Lines(release) {
		switch name, v, _ := strings.Cut(strings.TrimSpace(line), "="); name {
		case "ID":
			id = strings.Trim(v, `"`)
		case "ID_LIKE":
			like = strings.Trim(v, `"`)
		}
	}
	switch {
	case id == "ubuntu" || strings.Contains(like, "ubuntu") && id != "linuxmint":
		if arch != "amd64" {
			return ""
		}
		const file = "google-chrome-stable_current_amd64.deb"
		return `cd "$(mktemp -d)" && wget https://dl.google.com/linux/direct/` + file + " && sudo apt install ./" + file
	case install == "":
		return ""
	}
	return install + " chromium"
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
