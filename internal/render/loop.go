package render

import "bytes"

// LoopForever makes a GIF loop endlessly, as the displays play it: without
// the NETSCAPE2.0 extension (or with a loop count) browsers play it once.
// The pictures are not touched; other data is returned as it is.
func LoopForever(data []byte) []byte {
	if len(data) < 13 || !bytes.HasPrefix(data, []byte("GIF8")) {
		return data
	}
	if i := bytes.Index(data, []byte("NETSCAPE2.0")); i >= 0 {
		// sub-block: 03 01 <count lo> <count hi> 00
		if j := i + 11; j+4 < len(data) && data[j] == 3 && data[j+1] == 1 {
			if data[j+2] == 0 && data[j+3] == 0 {
				return data
			}
			out := bytes.Clone(data)
			out[j+2], out[j+3] = 0, 0
			return out
		}
		return data
	}
	// after the header (6), the screen descriptor (7) and the global
	// colour table, if any
	at := 13
	if flags := data[10]; flags&0x80 != 0 {
		at += 3 << (flags&0x07 + 1)
	}
	if at > len(data) {
		return data
	}
	ext := []byte{0x21, 0xFF, 0x0B, 'N', 'E', 'T', 'S', 'C', 'A', 'P', 'E', '2', '.', '0', 0x03, 0x01, 0x00, 0x00, 0x00}
	out := make([]byte, 0, len(data)+len(ext))
	out = append(out, data[:at]...)
	out = append(out, ext...)
	return append(out, data[at:]...)
}
