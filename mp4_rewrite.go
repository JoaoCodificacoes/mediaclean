package mediaclean

import (
	"encoding/binary"
	"math"
	"sort"
)

// segment is a merged run of referenced file bytes and where it lands in the
// output's mdat payload (relative to the payload start).
type segment struct {
	start, end uint64 // file range, [start, end)
	newStart   uint64 // position in the output payload
}

// outFtyp is the file type of every stored clip. The input's is not copied,
// because its brand list has no length limit and could carry anything.
var outFtyp = []byte("\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41")

// outDinf says the media is in this file (flag 1), with no location text.
var outDinf = []byte("\x00\x00\x00\x24dinf" +
	"\x00\x00\x00\x1cdref\x00\x00\x00\x00\x00\x00\x00\x01" +
	"\x00\x00\x00\x0curl \x00\x00\x00\x01")

// rewriteClip builds the output: a fixed ftyp, moov with only the boxes
// needed to play (times zeroed, chunk offsets rebased), then one mdat holding
// only the bytes that chunks reference. moov comes before mdat so playback can
// start before the whole file has arrived.
func rewriteClip(c *clip) ([]byte, error) {
	segs, payloadLen, err := buildSegments(c)
	if err != nil {
		return nil, err
	}
	if payloadLen > math.MaxUint32-8 {
		return nil, badType()
	}
	// The moov size does not depend on the offset values (stco and co64 entries
	// have fixed width), so measure it with a placeholder base first.
	probe, err := buildMoov(c, segs, 0)
	if err != nil {
		return nil, err
	}
	base := uint64(len(outFtyp)) + uint64(len(probe)) + 8
	moov, err := buildMoov(c, segs, base)
	if err != nil {
		return nil, err
	}
	if len(moov) != len(probe) {
		return nil, badType()
	}
	out := make([]byte, 0, base+payloadLen)
	out = append(out, outFtyp...)
	out = append(out, moov...)
	out = binary.BigEndian.AppendUint32(out, uint32(payloadLen+8))
	out = append(out, "mdat"...)
	for _, s := range segs {
		out = append(out, c.data[s.start:s.end]...)
	}
	return out, nil
}

// buildSegments merges the chunk ranges of all tracks into disjoint segments.
// Chunks that share bytes are copied once, so a file cannot make the output
// larger than its input by pointing many chunks at the same data.
func buildSegments(c *clip) ([]segment, uint64, error) {
	var all []span
	for _, t := range c.tracks {
		all = append(all, t.spans...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].off < all[j].off })
	var segs []segment
	for _, s := range all {
		e, ok := s.end()
		if !ok {
			return nil, 0, badType()
		}
		if n := len(segs); n > 0 && s.off <= segs[n-1].end {
			if e > segs[n-1].end {
				segs[n-1].end = e
			}
			continue
		}
		segs = append(segs, segment{start: s.off, end: e})
	}
	var total uint64
	for i := range segs {
		segs[i].newStart = total
		size := segs[i].end - segs[i].start
		var ok bool
		if total, ok = addU64(total, size); !ok {
			return nil, 0, badType()
		}
	}
	return segs, total, nil
}

// mapOffset returns where file position off lands in the output payload. off
// must lie inside one segment; every chunk does, by construction.
func mapOffset(segs []segment, off uint64) (uint64, error) {
	i := sort.Search(len(segs), func(i int) bool { return segs[i].start > off }) - 1
	if i < 0 || off >= segs[i].end {
		return 0, badType()
	}
	return segs[i].newStart + (off - segs[i].start), nil
}

// boxWriter builds boxes and remembers the first error, so callers can build a
// whole tree and check once.
type boxWriter struct {
	err error
}

// box returns typ with the given parts as its payload, or nil after an error.
func (w *boxWriter) box(typ string, parts ...[]byte) []byte {
	if w.err != nil {
		return nil
	}
	var total uint64 = 8
	for _, p := range parts {
		var ok bool
		if total, ok = addU64(total, uint64(len(p))); !ok || total > math.MaxUint32 {
			w.err = badType()
			return nil
		}
	}
	out := make([]byte, 0, total)
	out = binary.BigEndian.AppendUint32(out, uint32(total))
	out = append(out, typ...)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// buildMoov writes the moov box for the clip. base is where the output mdat
// payload starts; chunk offsets are rebased to it.
func buildMoov(c *clip, segs []segment, base uint64) ([]byte, error) {
	w := &boxWriter{}
	parts := [][]byte{w.box("mvhd", w.zeroTimes(c.mvhd.body))}
	for _, t := range c.tracks {
		parts = append(parts, buildTrak(w, t, segs, base))
	}
	moov := w.box("moov", parts...)
	return moov, w.err
}

// buildTrak writes one trak: tkhd and edts, then mdia with mdhd, the handler
// (name blanked) and minf.
func buildTrak(w *boxWriter, t *track, segs []segment, base uint64) []byte {
	trakParts := [][]byte{w.box("tkhd", w.zeroTimes(t.tkhd.body))}
	if t.elst != nil {
		trakParts = append(trakParts, w.box("edts", t.elst.raw))
	}
	stbl := w.box("stbl", buildStbl(w, t, segs, base)...)
	minf := w.box("minf", t.mediaHdr.raw, outDinf, stbl)
	mdia := w.box("mdia", w.box("mdhd", w.zeroTimes(t.mdhd.body)), w.box("hdlr", w.blankName(t.hdlr.body)), minf)
	trakParts = append(trakParts, mdia)
	return w.box("trak", trakParts...)
}

// buildStbl returns the kept sample table boxes, with chunk offsets rebased.
func buildStbl(w *boxWriter, t *track, segs []segment, base uint64) [][]byte {
	var parts [][]byte
	for _, b := range t.stbl {
		if b.typ == "stsd" {
			parts = append(parts, t.stsd)
			continue
		}
		if b.typ == "stco" || b.typ == "co64" {
			parts = append(parts, w.box(b.typ, w.rebase(b, segs, base)))
			continue
		}
		parts = append(parts, b.raw)
	}
	return parts
}

// rebase returns the body of an stco or co64 box with every entry moved to its
// new file position. The entry width and count are unchanged.
func (w *boxWriter) rebase(b box, segs []segment, base uint64) []byte {
	if w.err != nil {
		return nil
	}
	body := append([]byte(nil), b.body...)
	count := int(binary.BigEndian.Uint32(body[4:8]))
	width := 4
	if b.typ == "co64" {
		width = 8
	}
	for i := 0; i < count; i++ {
		p := body[8+width*i:]
		var old uint64
		if width == 4 {
			old = uint64(binary.BigEndian.Uint32(p))
		} else {
			old = binary.BigEndian.Uint64(p)
		}
		rel, err := mapOffset(segs, old)
		if err != nil {
			w.err = err
			return nil
		}
		nw, ok := addU64(base, rel)
		if !ok || (width == 4 && nw > math.MaxUint32) {
			w.err = badType()
			return nil
		}
		if width == 4 {
			binary.BigEndian.PutUint32(p, uint32(nw))
		} else {
			binary.BigEndian.PutUint64(p, nw)
		}
	}
	return body
}

// zeroTimes returns an mvhd, tkhd or mdhd payload with its creation and
// modification times set to zero. They are the only times the rewrite keeps
// out, since they reveal when the file was made.
func (w *boxWriter) zeroTimes(body []byte) []byte {
	if w.err != nil {
		return nil
	}
	out := append([]byte(nil), body...)
	if len(out) < 4 {
		w.err = badType()
		return nil
	}
	switch out[0] {
	case 0:
		if len(out) < 12 {
			w.err = badType()
			return nil
		}
		clear(out[4:12])
	case 1:
		if len(out) < 20 {
			w.err = badType()
			return nil
		}
		clear(out[4:20])
	default:
		w.err = badType()
		return nil
	}
	return out
}

// blankName returns an hdlr payload with its free-text name removed. The name
// can carry anything, so only the fixed fields before it are kept.
func (w *boxWriter) blankName(body []byte) []byte {
	if w.err != nil {
		return nil
	}
	if len(body) < 24 {
		w.err = badType()
		return nil
	}
	return append(append([]byte(nil), body[:24]...), 0)
}
