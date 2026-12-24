// Package apps puts Outpost among the apps of the person, where they search for it, press it or pin it. It runs "outpost open", so the window opens on every
// desktop, also on one that shows no icon in the taskbar.
package apps

import (
	"os"
	"path/filepath"

	"github.com/oknormal/cloudready-outpost/internal/background"
)

// Name is what people read there, and ID what a desktop on Linux connects the window with it by.
const (
	Name = "CloudReady Outpost"
	ID   = "cloudready-outpost"

	// IconFile is the icon on Linux, in the folder of Outpost.
	IconFile = "icon.png"

	about = "The agents that run on this computer"
)

// Place is where a system has its apps.
type Place interface {
	// Add puts Outpost there, or makes what is there right.
	Add(program string) error
	// Remove takes it away. It is fine when there is nothing.
	Remove() error
}

// OfPerson are the apps of this person only, so it needs no rights.
type OfPerson struct {
	// Icon draws the icon as a PNG.
	Icon func(size int) []byte
	// Folder is that of Outpost. The icon is in it on Linux and Windows.
	Folder string
}

// keep writes a file when something else is there, because some desktops read all of their apps again after each change.
func keep(path string, data []byte, mode os.FileMode) error {
	if is, err := os.ReadFile(path); err == nil && string(is) == string(data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	part := path + ".new" // nobody reads half of it
	err := os.WriteFile(part, data, mode)
	if err == nil {
		err = os.Rename(part, path)
	}
	if err != nil {
		os.Remove(part)
	}
	return err
}

func gone(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// entry is for the apps of a desktop on Linux. StartupNotify has the desktop give a token along, with which the window comes to the front.
func entry(program, icon string) string {
	return `[Desktop Entry]
Type=Application
Name=` + Name + `
Comment=` + about + `
Exec=` + background.Exec(program, "open") + `
TryExec=` + background.Text(program) + `
Icon=` + background.Text(icon) + `
Terminal=false
StartupNotify=true
StartupWMClass=` + ID + `
Categories=Development;
Keywords=agents;Claude;
`
}

// opener is the program in the app of a Mac. It has the variables that Outpost has too, because an app gets a short PATH.
func opener(program string) string {
	return "#!/bin/sh\n" + background.Shell(program, "open") + "\n"
}

// info is for a Mac. LSUIElement keeps it out of the Dock: it is over as soon as the window is open.
const info = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>dev.cloudready.outpost.open</string>
	<key>CFBundleName</key>
	<string>` + Name + `</string>
	<key>CFBundleExecutable</key>
	<string>open</string>
	<key>CFBundleIconFile</key>
	<string>icon</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>LSUIElement</key>
	<true/>
</dict>
</plist>
`
