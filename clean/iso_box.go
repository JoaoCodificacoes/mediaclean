package clean

import (
	"fmt"
)

// isoBox is one ISO base media box (MP4, MOV, M4A, 3GP, F4V). start is the
// offset of its header, hdr the header length (8, or 16 with a 64-bit size),
// and end the offset just past the box.
type isoBox struct {
	typ   string
	start int
	hdr   int
	end   int
}

// payload returns the box content after its header.
func (b isoBox) payload(data []byte) []byte {
	return data[b.start+b.hdr : b.end]
}

// parseBoxes splits data[start:end] into boxes. A size of 0 means "to the end of
// the enclosing range" and a 64-bit size is read when the 32-bit size is 1. A
// box that claims more bytes than the range holds is malformed.
func parseBoxes(j *job, data []byte, start, end, depth int) ([]isoBox, error) {
	if depth > j.opts.MaxDepth {
		return nil, fmt.Errorf("%w: boxes nested more than %d levels", ErrLimit, j.opts.MaxDepth)
	}
	var boxes []isoBox
	pos := start
	for pos < end {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if end-pos < 8 {
			return nil, fmt.Errorf("%w: short box header", ErrMalformed)
		}
		size := uint64(be32(data, pos))
		typ := string(data[pos+4 : pos+8])
		hdr := 8
		switch size {
		case 1:
			if end-pos < 16 {
				return nil, fmt.Errorf("%w: short 64-bit box header", ErrMalformed)
			}
			size = be64(data, pos+8)
			hdr = 16
		case 0:
			size = uint64(end - pos)
		}
		if size < uint64(hdr) || size > uint64(end-pos) {
			return nil, fmt.Errorf("%w: box %q size is wrong", ErrMalformed, typ)
		}
		boxes = append(boxes, isoBox{typ: typ, start: pos, hdr: hdr, end: pos + int(size)})
		pos += int(size)
	}
	return boxes, nil
}

// findBox returns the first box of the given type, and whether it exists.
func findBox(boxes []isoBox, typ string) (isoBox, bool) {
	for _, b := range boxes {
		if b.typ == typ {
			return b, true
		}
	}
	return isoBox{}, false
}

// appendBox writes a box with the given type and payload. The header is 32-bit
// when the box fits in 32 bits, which is every box this package writes.
func appendBox(out []byte, typ string, payload []byte) []byte {
	n := len(payload) + 8
	out = appendBE32(out, uint32(n))
	out = append(out, typ...)
	return append(out, payload...)
}

// appendBE32 appends v in big-endian order.
func appendBE32(out []byte, v uint32) []byte {
	return append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// appendBE64 appends v in big-endian order.
func appendBE64(out []byte, v uint64) []byte {
	return append(out, byte(v>>56), byte(v>>48), byte(v>>40), byte(v>>32),
		byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// mediaKindForUDTA names the kind of a user-data item by its four-letter type.
// Items such as the GPS location (©xyz) and the device make and model are
// listed so the report says what was removed.
func mediaKindForUDTA(typ string) Kind {
	switch typ {
	case "\xa9xyz", "loci":
		return KindGPS
	case "\xa9mak", "\xa9mod", "\xa9mdl":
		return KindDevice
	case "\xa9ART", "\xa9aut", "\xa9wrt", "\xa9cpy", "\xa9grp", "\xa9src", "cprt":
		return KindAuthor
	case "\xa9day":
		return KindDates
	case "\xa9swr", "\xa9too", "\xa9enc":
		return KindSoftware
	case "\xa9cmt", "\xa9des", "\xa9nam", "\xa9inf", "\xa9lyr":
		return KindComment
	case "\xa9req", "\xa9key", "\xa9gen":
		return KindTags
	case "meta":
		return KindProvenance
	}
	return KindUserData
}
