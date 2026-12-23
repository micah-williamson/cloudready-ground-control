// Package psec starts programs in the sandbox that is part of Windows 11 ("process security environment").
//
// It is the part of Windows that Microsoft Execution Containers (MXC, github.com/microsoft/mxc) is made with. MXC itself isn't
// used: this calls the same functions of processmodel.dll, so there is no other program to bring along, and none of its telemetry.
// The layout of the specification is from MXC's ProcessSecurityEnvironment.fbs, MIT License, Copyright (c) Microsoft Corporation.
package psec

import (
	"encoding/binary"
	"net/netip"
	"slices"
)

// Spec says what is open. The zero value opens nothing but what Windows opens for every such sandbox.
type Spec struct {
	Capabilities []string // Of Windows, such as "internetClient"
	NoWindows    bool     // No calls to the part of Windows that draws. Many programs don't start with it
	UI           uint64   // Limits of JOB_OBJECT_UILIMIT, such as for the clipboard
	Write, Read  []string // Full paths of folders and files
	Deny         []string // Goes before what is above, and before what Windows opens. An opened path inside of it stays open
	Internet     bool     // Outgoing connections to addresses. Needs the capability too
	Blocked      []string // Networks that stay closed with Internet, such as "169.254.0.0/16"
}

// Encode writes it down as a FlatBuffer.
func (s Spec) Encode(minor uint16) []byte {
	egress := table{} // The default is to deny
	if s.Internet {
		egress[0] = uint8(1)
	}
	if len(s.Blocked) > 0 {
		to := []table{}
		for _, b := range s.Blocked {
			p := netip.MustParsePrefix(b)
			to = append(to, table{0: table{0: p.Addr().String(), 1: uint8(p.Bits())}})
		}
		egress[2] = []table{{0: to}}
	}
	network := table{1: egress}
	root := table{0: [2]uint16{1, minor}, 7: network}
	if len(s.Capabilities) > 0 {
		root[1] = join(s.Capabilities)
	}
	if s.NoWindows {
		root[2] = uint8(1)
	}
	if s.UI != 0 {
		root[3] = s.UI
	}
	for slot, paths := range map[int][]string{4: s.Write, 5: s.Read, 6: s.Deny} {
		if len(paths) > 0 {
			root[slot] = paths
		}
	}
	b := buffer{0, 0, 0, 0, 'P', 'S', 'E', 'C'}
	b.point(0, b.table(root))
	return b
}

func join(list []string) (all string) {
	for i, s := range list {
		if i > 0 {
			all += ","
		}
		all += s
	}
	return all
}

// A FlatBuffer, written from front to back: everything that something points to comes after it.
type (
	table  map[int]any // By slot
	buffer []byte
)

func (b *buffer) align(n int) {
	for len(*b)%n != 0 {
		*b = append(*b, 0)
	}
}

func (b *buffer) point(from, to int) { binary.LittleEndian.PutUint32((*b)[from:], uint32(to-from)) }

func (b *buffer) table(t table) (start int) {
	slots := []int{}
	for slot := range t {
		slots = append(slots, slot)
	}
	slices.Sort(slots)
	last := -1
	if len(slots) > 0 {
		last = slots[len(slots)-1]
	}
	// The list of where each field is goes first, then the table. All tables start at 8, so that a field of 8 bytes fits
	places := make([]uint16, last+1)
	size := 4
	for _, slot := range slots {
		n := 4
		switch t[slot].(type) {
		case uint8:
			n = 1
		case uint64:
			n = 8
		}
		for size%n != 0 {
			size++
		}
		places[slot] = uint16(size)
		size += n
	}
	head := 4 + 2*len(places)
	for (len(*b)+head)%8 != 0 {
		*b = append(*b, 0)
	}
	*b = binary.LittleEndian.AppendUint16(*b, uint16(head))
	*b = binary.LittleEndian.AppendUint16(*b, uint16(size))
	for _, p := range places {
		*b = binary.LittleEndian.AppendUint16(*b, p)
	}
	start = len(*b)
	*b = append(*b, make([]byte, size)...)
	binary.LittleEndian.PutUint32((*b)[start:], uint32(head))
	for _, slot := range slots {
		at := start + int(places[slot])
		switch v := t[slot].(type) {
		case uint8:
			(*b)[at] = v
		case uint64:
			binary.LittleEndian.PutUint64((*b)[at:], v)
		case [2]uint16:
			binary.LittleEndian.PutUint16((*b)[at:], v[0])
			binary.LittleEndian.PutUint16((*b)[at+2:], v[1])
		case string:
			b.point(at, b.text(v))
		case []string:
			b.align(4)
			list := len(*b)
			*b = binary.LittleEndian.AppendUint32(*b, uint32(len(v)))
			*b = append(*b, make([]byte, 4*len(v))...)
			b.point(at, list)
			for i, s := range v {
				b.point(list+4+4*i, b.text(s))
			}
		case []table:
			b.align(4)
			list := len(*b)
			*b = binary.LittleEndian.AppendUint32(*b, uint32(len(v)))
			*b = append(*b, make([]byte, 4*len(v))...)
			b.point(at, list)
			for i, t := range v {
				b.point(list+4+4*i, b.table(t))
			}
		case table:
			b.point(at, b.table(v))
		}
	}
	return start
}

func (b *buffer) text(s string) (start int) {
	b.align(4)
	start = len(*b)
	*b = binary.LittleEndian.AppendUint32(*b, uint32(len(s)))
	*b = append(append(*b, s...), 0)
	return start
}
