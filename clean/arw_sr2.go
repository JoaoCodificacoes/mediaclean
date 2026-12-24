package clean

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// Sony SR2 private block. A Sony ARW keeps a private block (IFD0 tag 0xc634, the
// SR2Private table). Its sub-IFD, at the offset in tag 0x7200 with the length in
// 0x7201, is encrypted with a key that the file stores in tag 0x7221. The key
// stream is the published Sony algorithm (the same as dcraw's sony_decrypt). It
// is not secret: it is a fixed constant in the files tested, so decrypting does
// not reveal a per-camera key such as the serial number.
//
// The cleaner decrypts the sub-IFD, keeps only the tags the decoder reads (found
// by the gate, see docs/results/raw.md), zeroes the rest, and encrypts it again.
// The keystream is XOR, so applying it twice returns the original bytes.

const (
	arwSR2TagPrivate = 0xc634 // IFD0: offset of the SR2Private table
	arwSR2TagSubOff  = 0x7200 // SR2Private: sub-IFD offset
	arwSR2TagSubLen  = 0x7201 // SR2Private: sub-IFD length
	arwSR2TagKey     = 0x7221 // SR2Private: decryption key, four bytes
)

// arwSR2Shape is the type and count a known sub-IFD picture tag must have. The
// tags are the ones exiftool's Sony SR2SubIFD table names for picture meaning; the
// types and counts were read from the tested bodies (all twenty gated samples).
type arwSR2Shape struct {
	typ  uint16
	cnts []uint32
	what string
}

// arwSR2Known maps the sub-IFD tags kept to their shape. An unknown tag is dropped
// even when it holds numbers: a counter, a serial or a lens ID is a number too.
// The 0x7302 and 0x7303 tags are not listed: no tested body has them, so their type
// and count are unknown here and they are dropped.
var arwSR2Known = map[uint16]arwSR2Shape{
	0x7310: {typ: 3, cnts: []uint32{4}, what: "black level"},
	0x7312: {typ: 8, cnts: []uint32{4}, what: "white balance"},
	0x7313: {typ: 8, cnts: []uint32{4}, what: "white balance"},
	0x7800: {typ: 8, cnts: []uint32{9}, what: "colour matrix"},
	0x7820: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7821: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7822: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7823: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7824: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7825: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7826: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7827: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7828: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x7829: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x782a: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x782b: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x782c: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x782d: {typ: 8, cnts: []uint32{3}, what: "white balance preset"},
	0x787f: {typ: 3, cnts: []uint32{1, 3}, what: "white level"},
	0x797d: {typ: 8, cnts: []uint32{17}, what: "lens correction (describes the lens used)"},
	0x7980: {typ: 8, cnts: []uint32{33}, what: "lens correction (describes the lens used)"},
	0x7982: {typ: 8, cnts: []uint32{17}, what: "lens correction (describes the lens used)"},
}

// arwSR2KnownOK reports whether a sub-IFD entry is a known picture tag with the
// expected type and count.
func arwSR2KnownOK(tag, typ uint16, cnt uint32) bool {
	sh, ok := arwSR2Known[tag]
	if !ok || sh.typ != typ {
		return false
	}
	for _, c := range sh.cnts {
		if c == cnt {
			return true
		}
	}
	return false
}

// arwKeystream is the Sony keystream: it XORs buf in place with the pad built
// from key. The pad state is the same as dcraw's sony_decrypt.
func arwKeystream(buf []byte, key uint32) {
	var pad [128]uint32
	k := key
	for p := 0; p < 4; p++ {
		k = k*48828125 + 1
		pad[p] = k
	}
	pad[3] = pad[3]<<1 | (pad[0]^pad[2])>>31
	for p := 4; p < 127; p++ {
		pad[p] = (pad[p-4]^pad[p-2])<<1 | (pad[p-3]^pad[p-1])>>31
	}
	for p := range pad {
		pad[p] = bits.ReverseBytes32(pad[p]) // htonl on a little-endian host
	}
	p := 127
	for i := 0; i+4 <= len(buf); i += 4 {
		pad[p&127] = pad[(p+1)&127] ^ pad[(p+65)&127]
		v := binary.LittleEndian.Uint32(buf[i:]) ^ pad[p&127]
		binary.LittleEndian.PutUint32(buf[i:], v)
		p++
	}
}

// arwSR2 rewrites the SR2 sub-IFD in place: only the kept tags survive, the rest of
// the window is zeroed, and the window is encrypted again. It returns the number
// of tags kept and of tags dropped. The window is claimed by the caller.
func (c *cr2Cleaner) arwSR2(tp int) (kept, dropped int, err error) {
	n, err := c.u16(tp)
	if err != nil {
		return 0, 0, err
	}
	table := map[uint16]uint32{}
	for i := 0; i < int(n); i++ {
		p := tp + 2 + 12*i
		tag, err := c.u16(p)
		if err != nil {
			return 0, 0, err
		}
		val, err := c.u32(p + 8)
		if err != nil {
			return 0, 0, err
		}
		table[tag] = val
	}
	off, okOff := table[arwSR2TagSubOff]
	length, okLen := table[arwSR2TagSubLen]
	key, okKey := table[arwSR2TagKey]
	if !okOff || !okLen || !okKey {
		return 0, 0, fmt.Errorf("%w: Sony SR2Private block has no sub-IFD offset, length or key", ErrMalformed)
	}
	if uint64(off)+uint64(length) > uint64(len(c.out)) || length < 2 {
		return 0, 0, fmt.Errorf("%w: Sony SR2 sub-IFD runs past the file", ErrMalformed)
	}
	win := c.out[off : off+length]
	dec := append([]byte(nil), win...)
	arwKeystream(dec, key)
	m := int(binary.LittleEndian.Uint16(dec))
	if m > 400 || 2+12*m+4 > len(dec) {
		return 0, 0, fmt.Errorf("%w: Sony SR2 sub-IFD entry count %d is out of range", ErrMalformed, m)
	}
	// The kept entries and their out-of-line values are rebuilt in a zeroed window:
	// entries first, values after the table, values at their original offsets from
	// the window start so their stored offsets stay valid after the rewrite.
	clean := make([]byte, len(dec))
	var keptIdx []int
	for i := 0; i < m; i++ {
		tag := binary.LittleEndian.Uint16(dec[2+12*i:])
		typ := binary.LittleEndian.Uint16(dec[2+12*i+2:])
		cnt := binary.LittleEndian.Uint32(dec[2+12*i+4:])
		if arwSR2KnownOK(tag, typ, cnt) {
			keptIdx = append(keptIdx, i)
		} else {
			dropped++
		}
	}
	binary.LittleEndian.PutUint16(clean, uint16(len(keptIdx)))
	for k, i := range keptIdx {
		e := dec[2+12*i : 2+12*i+12]
		copy(clean[2+12*k:], e)
		s, ok := valueSpanRaw(e)
		if !ok {
			continue
		}
		lo, hi := int(s.from)-int(off), int(s.to)-int(off)
		if lo < 2+12*m || hi > len(dec) || lo > hi {
			return 0, 0, fmt.Errorf("%w: Sony SR2 tag %#x value lies outside the sub-IFD", ErrMalformed, binary.LittleEndian.Uint16(e))
		}
		copy(clean[lo:hi], dec[lo:hi])
	}
	arwKeystream(clean, key)
	copy(c.out[off:off+length], clean)
	kept = len(keptIdx)
	return kept, m - kept, nil
}

// valueSpanRaw is valueSpan for a raw twelve-byte entry.
func valueSpanRaw(e []byte) (cr2Span, bool) {
	typ := binary.LittleEndian.Uint16(e[2:])
	cnt := binary.LittleEndian.Uint32(e[4:])
	val := binary.LittleEndian.Uint32(e[8:])
	size := uint64(cr2TypeSize(typ)) * uint64(cnt)
	if size <= 4 {
		return cr2Span{}, false
	}
	return cr2Span{from: int(val), to: int(uint64(val) + size)}, true
}
