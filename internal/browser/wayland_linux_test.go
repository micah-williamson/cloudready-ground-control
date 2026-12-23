package browser

import (
	"encoding/binary"
	"testing"
)

func told(number uint32, name string) []byte {
	b := binary.NativeEndian.AppendUint32(nil, number)
	b = binary.NativeEndian.AppendUint32(b, uint32(len(name)+1))
	b = append(b, name...)
	b = append(b, make([]byte, 4-len(name)%4)...)
	return binary.NativeEndian.AppendUint32(b, 1)
}

func TestWhatAWindowIsOffered(t *testing.T) {
	r := &registries{ids: map[uint32]bool{}, names: map[uint32]string{}}
	u := func(n uint32) []byte { return binary.NativeEndian.AppendUint32(nil, n) }
	if keep, err := r.asked(1, 1, u(2)); !keep || err != nil {
		t.Fatal(err)
	}
	for number, one := range map[uint32]struct {
		name string
		keep bool
	}{1: {"wl_compositor", true}, 2: {"zwlr_screencopy_manager_v1", false}, 3: {"zwp_virtual_keyboard_manager_v1", false}, 4: {"xdg_activation_v1", false},
		5: {"zwlr_data_control_manager_v1", false}, 6: {"xdg_wm_base", true}} {
		if keep, err := r.told(2, 0, told(number, one.name)); keep != one.keep || err != nil {
			t.Error(one.name, keep, err)
		}
		if _, err := r.asked(2, 0, told(number, one.name)); (err == nil) != one.keep {
			t.Error("asked for", one.name, err)
		}
	}
	// With the number of something else, or without having been told
	for _, b := range [][]byte{told(2, "wl_compositor"), told(1, "xdg_wm_base"), told(9, "wl_shm"), told(1, "zwlr_screencopy_manager_v1"), u(1), nil} {
		if _, err := r.asked(2, 0, b); err == nil {
			t.Errorf("%q", b)
		}
	}
	if keep, err := r.asked(3, 0, told(2, "zwlr_screencopy_manager_v1")); !keep || err != nil { // another object, where this means something else
		t.Error(err)
	}
}
