package mediaclean

import "encoding/binary"

// Structural MP4 limits. They bound work on hostile input: every count read
// from the file is checked against these before anything is allocated or
// looped over. They are constants, not Limits, because they protect the parser
// itself rather than set a policy.
const (
	maxBoxes    = 10_000 // boxes read in one file, all levels together
	maxBoxDepth = 8
	maxSamples  = 1 << 16 // samples (and chunks) per track: far above a 20 s clip
	maxTracks   = 2       // one video and at most one audio track
	maxMdats    = 8
)

// box is one ISO BMFF box. Offsets are absolute positions in the file, so
// chunk offsets from the sample tables can be matched against mdat payloads.
type box struct {
	typ  string
	off  uint64 // position of the box header in the file
	raw  []byte // the whole box, header included
	hdr  int    // header length: 8, or 16 for a 64-bit size
	body []byte // payload, after the header
}

// bodyOff is the absolute position of the payload.
func (b box) bodyOff() uint64 { return b.off + uint64(b.hdr) }

// boxReader reads boxes and counts them across the whole file. It also carries
// the Limits for the clip being parsed, so every parser can reach them.
type boxReader struct {
	count int
	lim   Limits
}

// read splits b into boxes. base is the absolute file position of b[0]. A box
// size of 0 means "to the end of the container", as in ISO BMFF.
func (r *boxReader) read(b []byte, base uint64, depth int) ([]box, error) {
	if depth > maxBoxDepth {
		return nil, badType()
	}
	var out []box
	pos := 0
	for pos < len(b) {
		bx, n, err := r.one(b[pos:], base+uint64(pos), len(b)-pos)
		if err != nil {
			return nil, err
		}
		out = append(out, bx)
		pos += n
	}
	return out, nil
}

// one reads the box at the start of b. remaining is the space left in the
// container, which bounds the box.
func (r *boxReader) one(b []byte, off uint64, remaining int) (box, int, error) {
	r.count++
	if r.count > maxBoxes || len(b) < 8 {
		return box{}, 0, badType()
	}
	size := uint64(binary.BigEndian.Uint32(b[:4]))
	hdr := 8
	switch size {
	case 0:
		size = uint64(remaining)
	case 1:
		if len(b) < 16 {
			return box{}, 0, badType()
		}
		size = binary.BigEndian.Uint64(b[8:16])
		hdr = 16
	}
	if size < uint64(hdr) || size > uint64(remaining) {
		return box{}, 0, badType()
	}
	n := int(size)
	bx := box{
		typ:  string(b[4:8]),
		off:  off,
		raw:  b[:n],
		hdr:  hdr,
		body: b[hdr:n],
	}
	return bx, n, nil
}

// children reads the boxes inside a container box.
func (r *boxReader) children(parent box, depth int) ([]box, error) {
	return r.read(parent.body, parent.bodyOff(), depth)
}

// findOne returns the single box of type typ in kids. It is refused when it
// is missing or appears more than once, since the rewrite needs exactly one.
func findOne(kids []box, typ string) (box, error) {
	var found []box
	for _, k := range kids {
		if k.typ == typ {
			found = append(found, k)
		}
	}
	if len(found) != 1 {
		return box{}, badType()
	}
	return found[0], nil
}

// span is a range of file bytes, [off, off+n).
type span struct {
	off, n uint64
}

// end returns the first position after s, or false when it overflows.
func (s span) end() (uint64, bool) {
	return addU64(s.off, s.n)
}

// addU64 returns a+b, or false when the sum overflows.
func addU64(a, b uint64) (uint64, bool) {
	s := a + b
	return s, s >= a
}
