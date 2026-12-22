//go:build windows

package background

import (
	"encoding/binary"
	"os"
	"os/user"
	"path/filepath"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

const taskName = "CloudReady Ground Control"

// system gives the full path of a program of Windows, so that no other one with the same name runs.
func system(program string) (string, error) {
	folder, err := windows.GetSystemDirectory()
	return filepath.Join(folder, program), err
}

func schtasks(arguments ...string) error {
	program, err := system("schtasks.exe")
	if err != nil {
		return err
	}
	return do(program, arguments...)
}

func install(program string) error {
	person, err := user.Current()
	if err != nil {
		return err
	}
	conhost, err := system("conhost.exe")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp("", "ground-control-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	data := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(task(person.Uid, conhost, program))) {
		data = binary.LittleEndian.AppendUint16(data, unit)
	}
	_, err = file.Write(data)
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	if err := schtasks("/create", "/f", "/tn", taskName, "/xml", file.Name()); err != nil {
		return err
	}
	if err := schtasks("/run", "/tn", taskName); err != nil {
		remove()
		return err
	}
	return nil
}

func remove() error {
	if schtasks("/query", "/tn", taskName) != nil {
		return nil // there is none
	}
	schtasks("/end", "/tn", taskName)
	return schtasks("/delete", "/f", "/tn", taskName)
}
