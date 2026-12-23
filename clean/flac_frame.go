package clean

import "fmt"

// This file walks FLAC audio frames exactly as the format defines them, so the
// end of the last frame is known from the bytes, not guessed. A frame is valid
// only when its header CRC-8, every subframe, the zero padding and the footer
// CRC-16 all check out. A CRC-16 match over the whole frame is what makes the
// walk exact; the header check alone could match by chance.

// flacStream holds the STREAMINFO values a frame may refer to: the sample size
// when the frame says "from STREAMINFO".
type flacStream struct {
	bps int
}

// flacCRC8Table and flacCRC16Table are built once. CRC-8 (polynomial 0x07) guards
// the frame header; CRC-16 (polynomial 0x8005) guards the whole frame.
var (
	flacCRC8Table  = buildFLACCRC8()
	flacCRC16Table = buildFLACCRC16()
)

func buildFLACCRC8() [256]byte {
	var t [256]byte
	for i := range t {
		c := byte(i)
		for k := 0; k < 8; k++ {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}

func buildFLACCRC16() [256]uint16 {
	var t [256]uint16
	for i := range t {
		c := uint16(i) << 8
		for k := 0; k < 8; k++ {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x8005
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}

func flacCRC8(b []byte) byte {
	var c byte
	for _, x := range b {
		c = flacCRC8Table[c^x]
	}
	return c
}

func flacCRC16(b []byte) uint16 {
	var c uint16
	for _, x := range b {
		c = c<<8 ^ flacCRC16Table[byte(c>>8)^x]
	}
	return c
}

// bitReader reads big-endian bit fields from a byte slice and never reads past
// its end. Every method reports failure instead of indexing out of range.
type bitReader struct {
	b   []byte
	pos int // next bit to read
}

func (r *bitReader) bitsLeft() int { return len(r.b)*8 - r.pos }

// read returns the next n bits (n at most 32).
func (r *bitReader) read(n int) (uint32, bool) {
	if n < 0 || n > 32 || n > r.bitsLeft() {
		return 0, false
	}
	var v uint32
	for n > 0 {
		off := r.pos & 7
		avail := 8 - off
		take := avail
		if take > n {
			take = n
		}
		chunk := (r.b[r.pos>>3] >> uint(avail-take)) & byte(1<<uint(take)-1)
		v = v<<uint(take) | uint32(chunk)
		r.pos += take
		n -= take
	}
	return v, true
}

// skip moves over n bits.
func (r *bitReader) skip(n int) bool {
	if n < 0 || n > r.bitsLeft() {
		return false
	}
	r.pos += n
	return true
}

// unary counts zero bits before the next one bit and consumes the one.
func (r *bitReader) unary() (int, bool) {
	zeros := 0
	for r.pos < len(r.b)*8 {
		bit := (r.b[r.pos>>3] >> uint(7-r.pos&7)) & 1
		r.pos++
		if bit == 1 {
			return zeros, true
		}
		zeros++
	}
	return 0, false
}

// flacCodedNumberLen returns the length of the UTF-8 style frame number that
// starts with byte b, or 0 when b cannot start one.
func flacCodedNumberLen(b byte) int {
	if b&0x80 == 0 {
		return 1
	}
	n := 0
	for m := byte(0x80); m != 0 && b&m != 0; m >>= 1 {
		n++
	}
	if n == 1 || n > 7 {
		return 0
	}
	return n
}

// flacFrameLen checks the frame that starts at data[pos] and returns its length
// in bytes, or ok false when the bytes are not a complete valid frame. work is
// the number of bytes read, so a caller can bound a search.
func flacFrameLen(data []byte, pos int, si flacStream) (n int, work int, ok bool) {
	if pos < 0 || pos+6 > len(data) || !flacSyncAt(data, pos) {
		return 0, 0, false
	}
	b2, b3 := data[pos+2], data[pos+3]
	if b3&1 != 0 || b2&0x0F == 15 {
		return 0, 0, false // reserved bit, or invalid sample rate code
	}
	bsCode := int(b2 >> 4)
	chCode := int(b3 >> 4)
	ssCode := int(b3>>1) & 7

	p := pos + 4
	cn := flacCodedNumberLen(data[p])
	if cn == 0 || p+cn > len(data) {
		return 0, 0, false
	}
	p += cn

	var blockSize int
	switch {
	case bsCode == 0:
		return 0, 0, false
	case bsCode == 1:
		blockSize = 192
	case bsCode <= 5:
		blockSize = 576 << uint(bsCode-2)
	case bsCode == 6:
		if p+1 > len(data) {
			return 0, 0, false
		}
		blockSize = int(data[p]) + 1
		p++
	case bsCode == 7:
		if p+2 > len(data) {
			return 0, 0, false
		}
		blockSize = int(data[p])<<8 | int(data[p+1]) + 1
		p += 2
	default:
		blockSize = 256 << uint(bsCode-8)
	}
	if blockSize < 16 || blockSize > 65536 {
		return 0, 0, false
	}
	switch srCode := data[pos+2] & 0x0F; srCode {
	case 12:
		p++
	case 13, 14:
		p += 2
	}
	if p+1 > len(data) {
		return 0, 0, false
	}
	if flacCRC8(data[pos:p]) != data[p] {
		return 0, 0, false
	}
	p++

	channels := 0
	switch {
	case chCode <= 7:
		channels = chCode + 1
	case chCode <= 10:
		channels = 2
	default:
		return 0, 0, false
	}

	var bps int
	switch ssCode {
	case 0:
		bps = si.bps
	case 1:
		bps = 8
	case 2:
		bps = 12
	case 4:
		bps = 16
	case 5:
		bps = 20
	case 6:
		bps = 24
	case 7:
		bps = 32 // libFLAC 1.4 and later write 32-bit streams with this code
	default:
		return 0, 0, false
	}
	if bps <= 0 {
		return 0, 0, false
	}

	r := &bitReader{b: data, pos: p * 8}
	for ch := 0; ch < channels; ch++ {
		sub := bps
		if (chCode == 8 && ch == 1) || (chCode == 9 && ch == 0) || (chCode == 10 && ch == 1) {
			sub++ // the side channel of a stereo pair needs one more bit
		}
		if !flacSubframe(r, blockSize, sub) {
			return 0, r.pos / 8, false
		}
	}
	// Padding to a byte boundary must be zero.
	if rem := r.pos & 7; rem != 0 {
		v, ok := r.read(8 - rem)
		if !ok || v != 0 {
			return 0, r.pos / 8, false
		}
	}
	end := r.pos / 8
	if end+2 > len(data) {
		return 0, end, false
	}
	if flacCRC16(data[pos:end]) != uint16(data[end])<<8|uint16(data[end+1]) {
		return 0, end, false
	}
	return end + 2 - pos, end + 2 - pos, true
}

// flacSubframe checks one subframe of blockSize samples at bit position r.pos.
func flacSubframe(r *bitReader, blockSize, bps int) bool {
	pad, ok := r.read(1)
	if !ok || pad != 0 {
		return false
	}
	typ, ok := r.read(6)
	if !ok {
		return false
	}
	wasted, ok := r.read(1)
	if !ok {
		return false
	}
	if wasted == 1 {
		z, ok := r.unary()
		if !ok {
			return false
		}
		shift := z + 1
		if shift >= bps {
			return false
		}
		bps -= shift
	}
	switch {
	case typ == 0: // CONSTANT
		return r.skip(bps)
	case typ == 1: // VERBATIM
		return r.skip(blockSize * bps)
	case typ >= 8 && typ <= 12: // FIXED, order 0 to 4
		order := int(typ) - 8
		if order >= blockSize || !r.skip(order*bps) {
			return false
		}
		return flacResidual(r, blockSize, order)
	case typ >= 32: // LPC, order 1 to 32
		order := int(typ - 31)
		if order >= blockSize || !r.skip(order*bps) {
			return false
		}
		prec, ok := r.read(4)
		if !ok || prec == 15 {
			return false
		}
		if _, ok := r.read(5); !ok { // shift
			return false
		}
		if !r.skip(order * (int(prec) + 1)) {
			return false
		}
		return flacResidual(r, blockSize, order)
	}
	return false // reserved subframe type
}

// flacResidual checks a Rice-coded residual: the coding method, the partitions
// and every quotient and remainder, or the raw escape form.
func flacResidual(r *bitReader, blockSize, order int) bool {
	method, ok := r.read(2)
	if !ok {
		return false
	}
	paramBits, escape := 0, uint32(0)
	switch method {
	case 0:
		paramBits, escape = 4, 15
	case 1:
		paramBits, escape = 5, 31
	default:
		return false
	}
	po, ok := r.read(4)
	if !ok {
		return false
	}
	parts := 1 << po
	if blockSize%parts != 0 {
		return false
	}
	per := blockSize / parts
	for i := 0; i < parts; i++ {
		n := per
		if i == 0 {
			n = per - order
			if n < 0 {
				return false
			}
		}
		param, ok := r.read(paramBits)
		if !ok {
			return false
		}
		if param == escape {
			raw, ok := r.read(5)
			if !ok || !r.skip(n*int(raw)) {
				return false
			}
			continue
		}
		for s := 0; s < n; s++ {
			if _, ok := r.unary(); !ok {
				return false
			}
			if !r.skip(int(param)) {
				return false
			}
		}
	}
	return true
}

// flacSyncAt reports whether a frame sync code (0xFFF8 or 0xFFF9) starts at p.
func flacSyncAt(data []byte, p int) bool {
	return p >= 0 && p+1 < len(data) && data[p] == 0xFF && data[p+1]&0xFE == 0xF8
}

// flacWalker finds frames and bounds the work of every search. The budget is
// generous for any real file (each byte is read a small number of times) and
// stops a hostile file that is full of almost-frames.
type flacWalker struct {
	j      *job
	data   []byte
	si     flacStream
	spent  int
	budget int
}

func newFLACWalker(j *job, data []byte, si flacStream) *flacWalker {
	return &flacWalker{j: j, data: data, si: si, budget: 4*len(data) + 1<<20}
}

// frameAt checks the frame at p and charges its work to the budget.
func (w *flacWalker) frameAt(p int) (int, bool, error) {
	n, work, ok := flacFrameLen(w.data, p, w.si)
	w.spent += work
	if w.spent > w.budget {
		return 0, false, fmt.Errorf("%w: FLAC frames exceed the work limit", ErrLimit)
	}
	return n, ok, nil
}

// findFrame returns the first offset at or after from where a valid frame
// starts, or -1 when there is none.
func (w *flacWalker) findFrame(from int) (int, error) {
	for p := from; p+1 < len(w.data); p++ {
		if !flacSyncAt(w.data, p) {
			continue
		}
		if err := w.j.tick(); err != nil {
			return -1, err
		}
		_, ok, err := w.frameAt(p)
		if err != nil {
			return -1, err
		}
		if ok {
			return p, nil
		}
	}
	return -1, nil
}

// walk returns the offset of the first audio frame at or after pos and the
// offset just past the last valid frame. Bytes between pos and first, and bytes
// from end to the end of the file, are not audio; the caller reports them.
// walk refuses when the frames cannot be followed: a damaged frame where a
// frame should end, or valid frames after a gap.
func (w *flacWalker) walk(pos int) (first, end int, err error) {
	first, err = w.findFrame(pos)
	if err != nil {
		return 0, 0, err
	}
	if first < 0 {
		return 0, 0, fmt.Errorf("%w: FLAC has no valid audio frame", ErrMalformed)
	}
	p := first
	for {
		if err := w.j.tick(); err != nil {
			return 0, 0, err
		}
		n, ok, err := w.frameAt(p)
		if err != nil {
			return 0, 0, err
		}
		if !ok {
			break
		}
		p += n
	}
	if flacSyncAt(w.data, p) {
		return 0, 0, fmt.Errorf("%w: FLAC frame is damaged", ErrMalformed)
	}
	if p < len(w.data) {
		next, err := w.findFrame(p + 1)
		if err != nil {
			return 0, 0, err
		}
		if next >= 0 {
			return 0, 0, fmt.Errorf("%w: data between FLAC frames", ErrMalformed)
		}
	}
	return first, p, nil
}
