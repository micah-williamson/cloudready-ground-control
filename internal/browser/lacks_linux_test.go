package browser

import (
	"strings"
	"testing"
)

func TestUnboxed(t *testing.T) {
	for said, want := range map[string]string{
		"bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted\n": "sandbox of the window (bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted)",
		"[9:9:FATAL:setuid_sandbox_host.cc:172] The SUID sandbox helper binary was found, but is not configured correctly. Rather than run without sandboxing I'm aborting now.": "its own sandbox",
		"[9:9:FATAL:zygote_host_impl_linux.cc:128] No usable sandbox! If you are running on Ubuntu 23.10+":                                                                       "its own sandbox",
		"[9:9:WARNING:chrome_main_linux.cc:84] Read channel stable":                                                                                                              "",
	} {
		if got := string(unboxed(said)); !strings.Contains(got, want) || (got == "") != (want == "") {
			t.Errorf("%q: %q", said, got)
		}
	}
}

func TestWhatAWindowLacks(t *testing.T) {
	const ubuntu, debian, mint, fedora = "ID=ubuntu\nID_LIKE=debian\n", "ID=debian\n", "ID=linuxmint\nID_LIKE=\"ubuntu debian\"\n", "ID=fedora\n"
	x, wayland := []string{"DISPLAY=:0"}, []string{"DISPLAY=:0", "WAYLAND_DISPLAY=wayland-0"}
	for _, c := range []struct {
		release, arch, there string
		screen               []string
		xauth                bool
		want                 []string // a part of each fix
	}{
		{ubuntu, "amd64", "/opt/google/chrome/chrome", x, true, nil},
		{ubuntu, "amd64", "/opt/google/chrome/chrome", x, false, []string{"sudo apt install xauth"}},
		{ubuntu, "amd64", "/opt/google/chrome/chrome", wayland, false, nil},
		{ubuntu, "amd64", "/opt/google/chrome/chrome", nil, false, nil},
		{ubuntu, "amd64", "/snap/bin/chromium", x, true, []string{"google-chrome-stable"}},
		{ubuntu, "arm64", "", x, true, []string{""}},
		{debian, "arm64", "", x, true, []string{"sudo apt install chromium"}},
		{mint, "amd64", "", x, true, []string{"sudo apt install chromium"}},
		{fedora, "amd64", "", x, false, []string{"sudo dnf install chromium", "sudo dnf install xorg-x11-xauth"}},
		{"ID=other\n", "amd64", "", x, false, []string{"", ""}},
	} {
		got := lacks(c.screen, c.release, c.arch, func(p string) bool { return p == c.there }, c.xauth)
		if len(got) != len(c.want) {
			t.Errorf("%+v: %v", c, got)
			continue
		}
		for i, p := range got {
			if p.What == "" || !strings.Contains(p.Fix, c.want[i]) || (p.Fix == "") != (c.want[i] == "") {
				t.Errorf("%+v: %v", c, p)
			}
		}
	}
}
