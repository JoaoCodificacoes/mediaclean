package clean

import (
	"encoding/binary"
	"fmt"
)

// EBML is the binary format under Matroska and WebM. An element is an ID, a
// size and a payload. IDs keep their length marker bits; sizes drop them, and a
// size whose value bits are all ones means "unknown size".

// ebmlElement is one element read from a file. body is a view into the file.
type ebmlElement struct {
	id          uint32
	start       int    // offset of the first byte of the ID
	body        []byte // payload, a view into the file
	dataStart   int    // offset of the payload
	end         int    // offset just after the element
	unknownSize bool   // the size field was "unknown" (all value bits set)
}

// ebmlVintLen returns the length in bytes (1 to 8) of a variable-length integer
// whose first byte is first, or 0 when first is zero (no length marker).
func ebmlVintLen(first byte) int {
	for i := 1; i <= 8; i++ {
		if first&(0x80>>(i-1)) != 0 {
			return i
		}
	}
	return 0
}

// ebmlReadID reads an element ID at off. IDs are 1 to 4 bytes long and keep
// their marker bits, so the value is the same as the hexadecimal ID in the spec.
func ebmlReadID(b []byte, off int) (uint32, int, error) {
	if off < 0 || off >= len(b) {
		return 0, 0, fmt.Errorf("%w: element ID past the end", ErrMalformed)
	}
	n := ebmlVintLen(b[off])
	if n == 0 || n > 4 || off+n > len(b) {
		return 0, 0, fmt.Errorf("%w: bad element ID length", ErrMalformed)
	}
	var id uint32
	for i := 0; i < n; i++ {
		id = id<<8 | uint32(b[off+i])
	}
	return id, n, nil
}

// ebmlReadSize reads an element size at off. It returns the value, its length
// in bytes and whether the size is unknown.
func ebmlReadSize(b []byte, off int) (uint64, int, bool, error) {
	if off < 0 || off >= len(b) {
		return 0, 0, false, fmt.Errorf("%w: element size past the end", ErrMalformed)
	}
	n := ebmlVintLen(b[off])
	if n == 0 || off+n > len(b) {
		return 0, 0, false, fmt.Errorf("%w: bad element size length", ErrMalformed)
	}
	v := uint64(b[off] & (0xFF >> n))
	for i := 1; i < n; i++ {
		v = v<<8 | uint64(b[off+i])
	}
	unknown := v == (uint64(1)<<(7*n))-1
	return v, n, unknown, nil
}

// ebmlNext reads the element at off whose size is known. It refuses an element
// that runs past the end of b, so a lying size can never reach past the data.
func ebmlNext(b []byte, off int) (ebmlElement, error) {
	id, idLen, err := ebmlReadID(b, off)
	if err != nil {
		return ebmlElement{}, err
	}
	size, sizeLen, unknown, err := ebmlReadSize(b, off+idLen)
	if err != nil {
		return ebmlElement{}, err
	}
	if unknown {
		return ebmlElement{}, fmt.Errorf("%w: unknown size where a size is required", ErrMalformed)
	}
	dataStart := off + idLen + sizeLen
	if size > uint64(len(b)-dataStart) {
		return ebmlElement{}, fmt.Errorf("%w: element %X runs past its parent", ErrMalformed, id)
	}
	end := dataStart + int(size)
	return ebmlElement{id: id, start: off, body: b[dataStart:end], dataStart: dataStart, end: end}, nil
}

// ebmlUint decodes an EBML unsigned integer payload. Payloads longer than eight
// bytes are refused.
func ebmlUint(body []byte) (uint64, bool) {
	if len(body) == 0 || len(body) > 8 {
		return 0, false
	}
	var v uint64
	for _, c := range body {
		v = v<<8 | uint64(c)
	}
	return v, true
}

// ebmlVintBytes encodes v as a minimal variable-length integer (used for sizes).
func ebmlVintBytes(v uint64) []byte {
	for n := 1; n <= 8; n++ {
		if v < (uint64(1)<<(7*n))-1 {
			out := make([]byte, n)
			for i := n - 1; i >= 0; i-- {
				out[i] = byte(v)
				v >>= 8
			}
			out[0] |= 0x80 >> (n - 1)
			return out
		}
	}
	return nil
}

// ebmlIDBytes returns the bytes of an element ID as they appear in a file.
func ebmlIDBytes(id uint32) []byte {
	switch {
	case id>>24 != 0:
		return []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	case id>>16 != 0:
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	case id>>8 != 0:
		return []byte{byte(id >> 8), byte(id)}
	}
	return []byte{byte(id)}
}

// appendEBML appends an element with a minimal size field.
func appendEBML(dst []byte, id uint32, body []byte) []byte {
	dst = append(dst, ebmlIDBytes(id)...)
	dst = append(dst, ebmlVintBytes(uint64(len(body)))...)
	return append(dst, body...)
}

// appendEBMLFixed appends an element whose size field is always eight bytes.
// Its length therefore does not depend on the body length, which lets a
// writer fill in offsets later without moving anything.
func appendEBMLFixed(dst []byte, id uint32, body []byte) []byte {
	dst = append(dst, ebmlIDBytes(id)...)
	n := uint64(len(body))
	dst = append(dst, 0x01, byte(n>>48), byte(n>>40), byte(n>>32), byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	return append(dst, body...)
}

// ebmlFixedSizeLen is the length of the size field written by appendEBMLFixed.
const ebmlFixedSizeLen = 8

// ebmlPutFixed overwrites the eight-byte size or value at off with v.
func ebmlPutFixed(dst []byte, off int, v uint64) {
	binary.BigEndian.PutUint64(dst[off:off+8], v)
}

// ebmlUintBytes encodes v in the fewest bytes (at least one).
func ebmlUintBytes(v uint64) []byte {
	var b []byte
	for {
		b = append([]byte{byte(v)}, b...)
		v >>= 8
		if v == 0 {
			return b
		}
	}
}
