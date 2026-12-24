//go:build darwin && cgo

package window

import (
	"os"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/systray"
)

// The window needs the main thread, as in the program: the icon has it while the tests run.
func TestMain(m *testing.M) {
	code := 1
	systray.Run(func() {
		code = m.Run()
		systray.Quit()
	}, nil)
	os.Exit(code)
}

func skipReal(error) bool { return false } // each Mac has the web view
