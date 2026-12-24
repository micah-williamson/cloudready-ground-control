package window

import (
	"os"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCapture(t *testing.T) {
	w := New(Config{Folder: t.TempDir() + "/w", Times: Usual, Act: func(Action) {}, Lost: func(error) {}, Log: t.Logf})
	defer w.End()
	w.Show(State{Name: "sam-desktop", Line: "1 of 6 agents, 1 working", Status: Status{Text: "Connected", Tone: Good}, Products: []Product{{Name: "Orchard", Agents: []Agent{{ID: "start_1", Name: "Console agent, Orchard", Chat: true, Doing: Status{Text: "Working", Tone: Good}}}}}})
	if err := w.Open(Open{At: &Point{1270, 790}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	over := make(chan bool)
	name, _ := windows.UTF16PtrFromString(os.Getenv("CAPTURE"))
	w.system.later(func() {
		s := w.runs.view.(*shell)
		var r windows.Rect
		windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowRect").Call(uintptr(s.window), uintptr(unsafe.Pointer(&r)))
		t.Log("scale", s.scale(), "size", w.runs.size, "window", r)
		var stream uintptr
		windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHCreateStreamOnFileW").Call(uintptr(unsafe.Pointer(name)), 0x1001, uintptr(unsafe.Pointer(&stream)))
		t.Log(s.page.call(30, 0, stream, on(guid("{697e05e9-3d8f-45fa-96f4-8ffe1ededaf5}"), func(r uintptr, _ *object) { t.Log(failed(r)); close(over) })))
	})
	select {
	case <-over:
	case <-time.After(10 * time.Second):
		t.Error("no picture")
	}
}
