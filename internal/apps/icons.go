package apps

import "encoding/binary"

// ico has PNGs in the format of Windows.
func ico(draw func(size int) []byte) []byte {
	sizes := []int{16, 24, 32, 48, 64, 256}
	head := binary.LittleEndian.AppendUint16(nil, 0)
	head = binary.LittleEndian.AppendUint16(head, 1)
	head = binary.LittleEndian.AppendUint16(head, uint16(len(sizes)))
	var body []byte
	for _, size := range sizes {
		p := draw(size)
		head = append(head, byte(size), byte(size), 0, 0, 1, 0, 32, 0) // 256 is written as 0
		head = binary.LittleEndian.AppendUint32(head, uint32(len(p)))
		head = binary.LittleEndian.AppendUint32(head, uint32(6+16*len(sizes)+len(body)))
		body = append(body, p...)
	}
	return append(head, body...)
}

// icns has them in that of a Mac.
func icns(draw func(size int) []byte) []byte {
	var body []byte
	for _, one := range []struct {
		kind string
		size int
	}{{"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024}} {
		p := draw(one.size)
		body = append(binary.BigEndian.AppendUint32(append(body, one.kind...), uint32(8+len(p))), p...)
	}
	return append(binary.BigEndian.AppendUint32([]byte("icns"), uint32(8+len(body))), body...)
}
