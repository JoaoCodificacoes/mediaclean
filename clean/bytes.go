package clean

import (
	"encoding/binary"
)

// Every read from file data goes through these helpers. They return ok=false
// instead of panicking when the offset or length is outside the data, so a
// parser can turn any short read into ErrMalformed.

// be16 reads a big-endian uint16 at off.
func be16(b []byte, off int) (uint16, bool) {
	if off < 0 || off > len(b)-2 {
		return 0, false
	}
	return binary.BigEndian.Uint16(b[off:]), true
}

// be32 reads a big-endian uint32 at off, returning 0 when out of range. Callers
// use it only after checking the length, or treat 0 as a malformed value.
func be32(b []byte, off int) uint32 {
	if off < 0 || off > len(b)-4 {
		return 0
	}
	return binary.BigEndian.Uint32(b[off:])
}

// be64 reads a big-endian uint64 at off, returning 0 when out of range.
func be64(b []byte, off int) uint64 {
	if off < 0 || off > len(b)-8 {
		return 0
	}
	return binary.BigEndian.Uint64(b[off:])
}

// le16 reads a little-endian uint16 at off, returning 0 when out of range.
func le16(b []byte, off int) uint16 {
	if off < 0 || off > len(b)-2 {
		return 0
	}
	return binary.LittleEndian.Uint16(b[off:])
}

// le32 reads a little-endian uint32 at off, returning 0 when out of range.
func le32(b []byte, off int) uint32 {
	if off < 0 || off > len(b)-4 {
		return 0
	}
	return binary.LittleEndian.Uint32(b[off:])
}

// putBE32 appends v as a big-endian uint32.
func putBE32(dst []byte, v uint32) []byte {
	return binary.BigEndian.AppendUint32(dst, v)
}

// putLE32 appends v as a little-endian uint32.
func putLE32(dst []byte, v uint32) []byte {
	return binary.LittleEndian.AppendUint32(dst, v)
}

// sub returns b[off:off+n] and true when the range lies inside b.
func sub(b []byte, off, n int) ([]byte, bool) {
	if off < 0 || n < 0 || off > len(b) || n > len(b)-off {
		return nil, false
	}
	return b[off : off+n], true
}
