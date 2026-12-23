package psec

import (
	"encoding/binary"
	"testing"
)

// reader follows a FlatBuffer as Windows does.
type reader []byte

func (r reader) to(at int) int { return at + int(binary.LittleEndian.Uint32(r[at:])) }

// field is where a field of a table is, or 0 without it.
func (r reader) field(table, slot int) int {
	list := table - int(int32(binary.LittleEndian.Uint32(r[table:])))
	if 4+2*slot >= int(binary.LittleEndian.Uint16(r[list:])) {
		return 0
	}
	if place := int(binary.LittleEndian.Uint16(r[list+4+2*slot:])); place != 0 {
		return table + place
	}
	return 0
}

func (r reader) text(at int) string {
	at = r.to(at)
	return string(r[at+4 : at+4+int(binary.LittleEndian.Uint32(r[at:]))])
}

func (r reader) texts(at int) (list []string) {
	at = r.to(at)
	for i := range int(binary.LittleEndian.Uint32(r[at:])) {
		list = append(list, r.text(at+4+4*i))
	}
	return list
}

func TestEncode(t *testing.T) {
	r := reader(Spec{Capabilities: []string{"a", "bc"}, UI: 0x9e, Write: []string{`C:\p`, `C:\ü`}, Read: []string{`C:\r`}, Internet: true, Blocked: []string{"169.254.0.0/16"}}.Encode(0))
	if string(r[4:8]) != "PSEC" {
		t.Fatal("no name")
	}
	root := r.to(0)
	if root%8 != 0 || binary.LittleEndian.Uint16(r[r.field(root, 0):]) != 1 {
		t.Error("the version is wrong")
	}
	if got := r.text(r.field(root, 1)); got != "a,bc" {
		t.Error(got)
	}
	if at := r.field(root, 3); at%8 != 0 || binary.LittleEndian.Uint64(r[at:]) != 0x9e {
		t.Error("the limits are wrong")
	}
	if got := r.texts(r.field(root, 4)); len(got) != 2 || got[0] != `C:\p` || got[1] != `C:\ü` {
		t.Error(got)
	}
	if got := r.texts(r.field(root, 5)); len(got) != 1 || got[0] != `C:\r` {
		t.Error(got)
	}
	if r.field(root, 6) != 0 || r.field(root, 2) != 0 {
		t.Error("something is there that nobody asked for")
	}
	egress := r.to(r.field(r.to(r.field(root, 7)), 1))
	if r[r.field(egress, 0)] != 1 {
		t.Error("the internet is closed")
	}
	rules := r.to(r.field(egress, 2))
	to := r.to(r.field(r.to(rules+4), 0))
	network := r.to(r.field(r.to(to+4), 0))
	if r.text(r.field(network, 0)) != "169.254.0.0" || r[r.field(network, 1)] != 16 {
		t.Error("the closed network is wrong")
	}
	r = reader(Spec{}.Encode(0))
	if r.field(r.to(r.field(r.to(r.field(r.to(0), 7)), 1)), 0) != 0 {
		t.Error("the internet is open without asking")
	}
}
