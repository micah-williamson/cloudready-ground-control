//go:build linux

package browser

import (
	"encoding/binary"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
)

// On Wayland, a program doesn't see other windows. But some desktops offer more to every program, such as pictures of the screen, a keyboard to type
// with, or all that is copied. So the browser gets a socket of Ground Control, which only passes on what a window needs. All else isn't announced to the
// browser, and a connection that asks for it anyway ends.

// offered is what a window needs. xdg_activation_v1 isn't in it: with that, a window can ask for the keyboard.
var offered = []string{
	"wl_compositor", "wl_subcompositor", "wl_shm", "wl_seat", "wl_output", "wl_data_device_manager", "xdg_wm_base", "xdg_wm_dialog_v1",
	"zxdg_decoration_manager_v1", "zxdg_output_manager_v1", "wp_viewporter", "wp_fractional_scale_manager_v1", "wp_presentation", "wp_cursor_shape_manager_v1",
	"wp_single_pixel_buffer_manager_v1", "wp_alpha_modifier_v1", "zwp_text_input_manager_v1", "zwp_text_input_manager_v3", "zwp_pointer_gestures_v1",
	"zwp_relative_pointer_manager_v1", "zwp_pointer_constraints_v1", "zwp_primary_selection_device_manager_v1",
}

type waylandScreen struct{ socket string }

func newWayland(env []string) (*waylandScreen, error) {
	p := value(env, "WAYLAND_DISPLAY")
	if !filepath.IsAbs(p) {
		folder := value(env, "XDG_RUNTIME_DIR")
		if !filepath.IsAbs(folder) {
			return nil, Problem("the screen can't be found: XDG_RUNTIME_DIR is missing")
		}
		p = filepath.Join(folder, p)
	}
	return &waylandScreen{p}, nil
}

// registries are the objects that say what a desktop offers.
type registries struct {
	mu    sync.Mutex
	ids   map[uint32]bool
	names map[uint32]string // of what was offered, by number
}

func (w *waylandScreen) connect(here net.Conn) {
	defer here.Close()
	c, err := net.Dial("unix", w.socket)
	if err != nil {
		return
	}
	defer c.Close()
	a, b := here.(*net.UnixConn), c.(*net.UnixConn)
	r := &registries{ids: map[uint32]bool{}, names: map[uint32]string{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		pass(a, b, r.asked)
		a.Close()
		b.Close()
	}()
	pass(b, a, r.told)
	a.Close()
	b.Close()
	<-done
}

var errNotOffered = errors.New("the window asked for something that it isn't offered")

// asked looks at a message of the browser.
func (r *registries) asked(object uint32, code uint16, body []byte) (keep bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	const display, getRegistry, bind = 1, 1, 0
	switch {
	case object == display && code == getRegistry:
		if len(body) != 4 {
			return false, errNotOffered
		}
		r.ids[binary.NativeEndian.Uint32(body)] = true
	case r.ids[object]:
		if code != bind || len(body) < 8 {
			return false, errNotOffered
		}
		if name, ok := text(body[4:]); !ok || r.names[binary.NativeEndian.Uint32(body)] != name {
			return false, errNotOffered
		}
	}
	return true, nil
}

// told looks at a message of the desktop.
func (r *registries) told(object uint32, code uint16, body []byte) (keep bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ids[object] || len(body) < 4 {
		return true, nil
	}
	const global, remove = 0, 1
	number := binary.NativeEndian.Uint32(body)
	switch code {
	case global:
		name, ok := text(body[4:])
		if !ok || !slices.Contains(offered, name) {
			return false, nil
		}
		r.names[number] = name
	case remove:
		if r.names[number] == "" {
			return false, nil
		}
	}
	return true, nil
}

// text reads one that starts with its length, which counts the zero at its end.
func text(b []byte) (string, bool) {
	if len(b) < 4 {
		return "", false
	}
	n := int(binary.NativeEndian.Uint32(b))
	if n < 1 || n > len(b)-4 {
		return "", false
	}
	return string(b[4 : 4+n-1]), true
}

// pass copies messages in one direction, with the files that come with them, and leaves out those that `look` doesn't keep.
func pass(from, to *net.UnixConn, look func(object uint32, code uint16, body []byte) (bool, error)) {
	var data []byte
	var files []int
	defer func() {
		for _, f := range files {
			syscall.Close(f)
		}
	}()
	buffer, control := make([]byte, 1<<16), make([]byte, syscall.CmsgSpace(4*253))
	for {
		n, length, flags, _, err := from.ReadMsgUnix(buffer, control)
		if err != nil || n == 0 || flags&syscall.MSG_CTRUNC != 0 {
			return
		}
		if messages, err := syscall.ParseSocketControlMessage(control[:length]); err == nil {
			for _, m := range messages {
				if more, err := syscall.ParseUnixRights(&m); err == nil {
					files = append(files, more...)
				}
			}
		}
		data = append(data, buffer[:n]...)
		var out []byte
		for len(data) >= 8 {
			object, second := binary.NativeEndian.Uint32(data), binary.NativeEndian.Uint32(data[4:])
			size := int(second >> 16)
			if size < 8 || size%4 != 0 {
				return
			}
			if len(data) < size {
				break
			}
			keep, err := look(object, uint16(second), data[8:size])
			if err != nil {
				return
			}
			if keep {
				out = append(out, data[:size]...)
			}
			data = data[size:]
		}
		if len(out) == 0 {
			continue // files wait for the next message
		}
		var rights []byte
		if len(files) > 0 {
			rights = syscall.UnixRights(files...)
		}
		sent, _, err := to.WriteMsgUnix(out, rights, nil)
		for _, f := range files {
			syscall.Close(f)
		}
		files = nil
		if err == nil && sent < len(out) {
			_, err = to.Write(out[sent:])
		}
		if err != nil {
			return
		}
	}
}
