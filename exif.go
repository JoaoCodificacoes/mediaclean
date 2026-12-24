package mediaclean

// jpegOrientation returns the EXIF orientation (1-8) of a JPEG, or 1 when the
// file has none or its EXIF is malformed. Only the orientation tag is read:
// the rest of the metadata is dropped by re-encoding anyway, so there is no
// reason to interpret it. Every offset is bounds-checked, because the segment
// lengths and offsets come from the file.
func jpegOrientation(format string, data []byte) int {
	if format != formatJPEG {
		return 1
	}
	i := 2 // past the SOI marker
	for i+4 <= len(data) {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		if marker == 0xFF { // fill byte before a marker
			i++
			continue
		}
		if marker == 0xD9 || marker == 0xDA { // EOI or start of scan: no more headers
			return 1
		}
		segLen := int(data[i+2])<<8 | int(data[i+3])
		if segLen < 2 || i+2+segLen > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+segLen]
		if marker == 0xE1 {
			if o, ok := exifOrientation(seg); ok {
				return o
			}
		}
		i += 2 + segLen
	}
	return 1
}

// jpegIsBaseline reports whether the frame header is one of the two sequential
// kinds. Anything unclear answers false, so the caller assumes the kind that
// needs the most memory.
func jpegIsBaseline(data []byte) bool {
	i := 2 // past the SOI marker
	for i+4 <= len(data) && data[i] == 0xFF {
		switch marker := data[i+1]; marker {
		case 0xFF: // fill byte before a marker
			i++
			continue
		case 0xC0, 0xC1:
			return true
		case 0xC2, 0xD9, 0xDA: // progressive, or no frame header before the scan
			return false
		}
		i += 2 + (int(data[i+2])<<8 | int(data[i+3]))
	}
	return false
}

// jpegScans counts the scans of the main picture. Bytes inside a segment, such as an
// embedded thumbnail, and bytes after the end of the picture do not count.
func jpegScans(data []byte) int {
	n := 0
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			i++
			continue
		}
		switch marker := data[i+1]; {
		case marker == 0xFF: // fill byte before a marker
			i++
			continue
		case marker == 0x00, marker >= 0xD0 && marker <= 0xD7: // scan data or a restart
			i += 2
			continue
		case marker == 0xD9:
			return n
		case marker == 0xDA:
			n++
		}
		i += 2 + (int(data[i+2])<<8 | int(data[i+3]))
	}
	return n
}

// exifOrientation reads the orientation tag from an APP1 payload, if it holds
// an Exif block. ok is false when the tag is missing or out of range.
func exifOrientation(seg []byte) (int, bool) {
	const header = "Exif\x00\x00"
	if len(seg) < len(header)+8 || string(seg[:len(header)]) != header {
		return 0, false
	}
	tiff := seg[len(header):]
	var order binOrder
	switch string(tiff[:2]) {
	case "II":
		order = littleEndian
	case "MM":
		order = bigEndian
	default:
		return 0, false
	}
	if order.u16(tiff[2:4]) != 42 {
		return 0, false
	}
	ifd := int(order.u32(tiff[4:8]))
	if ifd < 0 || ifd+2 > len(tiff) {
		return 0, false
	}
	count := int(order.u16(tiff[ifd : ifd+2]))
	for k := 0; k < count; k++ {
		e := ifd + 2 + 12*k
		if e < 0 || e+12 > len(tiff) {
			return 0, false
		}
		if order.u16(tiff[e:e+2]) != 0x0112 { // Orientation
			continue
		}
		// Type 3 (SHORT) with count 1 keeps the value inline in the entry.
		if order.u16(tiff[e+2:e+4]) != 3 || order.u32(tiff[e+4:e+8]) != 1 {
			return 0, false
		}
		o := int(order.u16(tiff[e+8 : e+10]))
		return o, o >= 1 && o <= 8
	}
	return 0, false
}

// binOrder reads big- or little-endian integers from a slice of known length.
type binOrder bool

const (
	littleEndian binOrder = false
	bigEndian    binOrder = true
)

func (o binOrder) u16(b []byte) uint16 {
	if o == bigEndian {
		return uint16(b[0])<<8 | uint16(b[1])
	}
	return uint16(b[1])<<8 | uint16(b[0])
}

func (o binOrder) u32(b []byte) uint32 {
	if o == bigEndian {
		return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	}
	return uint32(b[3])<<24 | uint32(b[2])<<16 | uint32(b[1])<<8 | uint32(b[0])
}
