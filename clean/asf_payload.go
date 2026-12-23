package clean

import (
	"bytes"
	"fmt"
	"sort"
)

// asfStream is what the cleaner knows about one stream of an ASF file. Frames of
// the kinds jpeg, mpeg4, h264 and hevc are rewritten in place; the others are
// copied as they are (their codec configuration is checked when the stream
// properties are read).
type asfStream struct {
	number int
	kind   string
}

// asfProcessed reports whether frames of a stream kind are rewritten.
func asfProcessed(kind string) bool {
	switch kind {
	case "jpeg", "mpeg4", "h264", "hevc":
		return true
	}
	return false
}

// asfPktHeader is the parsed header of one data packet.
type asfPktHeader struct {
	padStart  int  // the packet data ends here; the padding follows
	multiple  bool // several payloads follow the header
	propFlags byte // property flags: the widths of the payload fields
	off       int  // first byte after the header: the payload count when several payloads follow
}

// asfPacketHeader parses the header of one data packet of len(pkt) bytes. The
// header is an optional error-correction block (flag bit 0x80 in the first
// byte), the length-type byte, the property byte, then the optional packet
// length, sequence, padding length, send time and duration fields. The data ends
// at the packet length when that field is present, else at the end of the
// packet; the padding is the last padding-length bytes of the data, and the
// bytes after the data are padding too.
func asfPacketHeader(pkt []byte) (asfPktHeader, error) {
	var h asfPktHeader
	if len(pkt) < 1 {
		return h, fmt.Errorf("%w: empty ASF packet", ErrMalformed)
	}
	// With error correction (top bit of the first byte), its data follows the
	// first byte and its length is in the low four bits. Without it, the length
	// flags start at the first byte: real files (for example V_000038.asf) use
	// packets that begin 0x11 0x5D.
	lenPos := 0
	if pkt[0]&0x80 != 0 {
		lenPos = 1 + int(pkt[0]&0x0F)
	}
	if lenPos+2 > len(pkt) {
		return h, fmt.Errorf("%w: ASF packet header runs past the packet", ErrMalformed)
	}
	lenFlags := pkt[lenPos]
	h.propFlags = pkt[lenPos+1]
	off := lenPos + 2
	pktLen := asfWidth(int(lenFlags>>5) & 3)
	seq := asfWidth(int(lenFlags>>1) & 3)
	pad := asfWidth(int(lenFlags>>3) & 3)
	end := len(pkt)
	if pktLen > 0 {
		v, ok := asfReadUint(pkt, off, pktLen)
		if !ok || v > uint64(len(pkt)) {
			return h, fmt.Errorf("%w: ASF packet length is larger than the packet", ErrMalformed)
		}
		end = int(v)
		off += pktLen
	}
	off += seq
	padLen := 0
	if pad > 0 {
		v, ok := asfReadUint(pkt, off, pad)
		if !ok {
			return h, fmt.Errorf("%w: ASF padding length runs past the packet", ErrMalformed)
		}
		padLen = int(v)
		off += pad
	}
	off += 6 // send time (4) and duration (2)
	if off > end || padLen > end-off {
		return h, fmt.Errorf("%w: ASF padding runs past the packet", ErrMalformed)
	}
	h.padStart = end - padLen
	h.multiple = lenFlags&1 != 0
	h.off = off
	return h, nil
}

// asfPayload is one payload of a data packet: a part of one media object.
type asfPayload struct {
	stream int
	obj    uint64 // media object number
	off    uint64 // where this part starts within the media object
	size   uint64 // media object size, when the replicated data carries it
	repl   int    // replicated data length; 1 is a compressed payload, 0 is none
	pos    int    // where the payload data starts within the packet
	n      int    // length of the payload data
}

// asfPayloads reads the payloads of one packet. The payloads must end exactly
// where the packet data ends; otherwise the layout is not understood and the
// error is returned.
func asfPayloads(pkt []byte, h asfPktHeader) ([]asfPayload, error) {
	// Property flags: bits 0-1 the stream number width, 2-3 the offset into the
	// media object, 4-5 the media object number, 6-7 the replicated data length.
	ot := asfWidth(int(h.propFlags>>4) & 3)
	ft := asfWidth(int(h.propFlags>>2) & 3)
	rt := asfWidth(int(h.propFlags>>6) & 3)
	sw := asfWidth(int(h.propFlags) & 3)
	if sw == 0 {
		return nil, fmt.Errorf("%w: ASF payload without a stream number", ErrUnsupported)
	}
	one := func(off int) (asfPayload, int, error) {
		var p asfPayload
		s, ok := asfReadUint(pkt, off, sw)
		if !ok {
			return p, off, fmt.Errorf("%w: ASF payload header runs past the packet", ErrMalformed)
		}
		p.stream = int(s & 0x7F)
		off += sw
		if p.obj, ok = asfReadUint(pkt, off, ot); !ok && ot > 0 {
			return p, off, fmt.Errorf("%w: ASF payload header runs past the packet", ErrMalformed)
		}
		off += ot
		if p.off, ok = asfReadUint(pkt, off, ft); !ok && ft > 0 {
			return p, off, fmt.Errorf("%w: ASF payload header runs past the packet", ErrMalformed)
		}
		off += ft
		rl, ok := asfReadUint(pkt, off, rt)
		if !ok || rt == 0 {
			return p, off, fmt.Errorf("%w: ASF payload without replicated data length", ErrUnsupported)
		}
		off += rt
		p.repl = int(rl)
		if rl >= 8 {
			p.size, ok = asfReadUint(pkt, off, 4)
			if !ok {
				return p, off, fmt.Errorf("%w: ASF replicated data runs past the packet", ErrMalformed)
			}
		}
		if int(rl) > h.padStart-off {
			return p, off, fmt.Errorf("%w: ASF replicated data runs past the packet", ErrMalformed)
		}
		off += int(rl)
		return p, off, nil
	}
	if !h.multiple {
		p, off, err := one(h.off)
		if err != nil {
			return nil, err
		}
		p.pos = off
		p.n = h.padStart - off
		if p.n < 0 {
			return nil, fmt.Errorf("%w: ASF payload runs past the packet", ErrMalformed)
		}
		return []asfPayload{p}, nil
	}
	if h.off >= len(pkt) {
		return nil, fmt.Errorf("%w: ASF payload count is missing", ErrMalformed)
	}
	count := int(pkt[h.off] & 0x3F)
	plw := asfWidth(int(pkt[h.off]>>6) & 3)
	off := h.off + 1
	if plw == 0 {
		return nil, fmt.Errorf("%w: ASF payloads without a length", ErrUnsupported)
	}
	var out []asfPayload
	for i := 0; i < count; i++ {
		p, next, err := one(off)
		if err != nil {
			return nil, err
		}
		pl, ok := asfReadUint(pkt, next, plw)
		if !ok {
			return nil, fmt.Errorf("%w: ASF payload length runs past the packet", ErrMalformed)
		}
		next += plw
		p.pos = next
		p.n = int(pl)
		if p.n > h.padStart-next {
			return nil, fmt.Errorf("%w: ASF payload runs past the packet", ErrMalformed)
		}
		out = append(out, p)
		off = next + p.n
	}
	if off != h.padStart {
		return nil, fmt.Errorf("%w: ASF payloads do not fill the packet", ErrUnsupported)
	}
	return out, nil
}

// asfFragment is a payload placed in the data object: its stream and media
// object, and where its bytes are (pos, n) in the data object.
type asfFragment struct {
	stream int
	obj    uint64
	off    uint64
	size   uint64
	repl   int
	pos    int
	n      int
}

// asfMediaKey identifies one media object. The media object number can be one
// byte and wrap, so the generation counts how often the number has started a new
// object within the stream.
type asfMediaKey struct {
	stream int
	obj    uint64
	gen    int
}

// asfOpen tracks the newest object of one stream and media object number.
type asfOpen struct {
	gen     int
	hasZero bool // a fragment at offset zero has been seen for this generation
}

// asfRewriteMedia rewrites the media objects of the processed streams in place.
// Each object is put together from its fragments, rewritten at its full length,
// and its bytes are copied back to the fragments. Objects that cannot be
// rewritten this way (compressed payloads, gaps, unknown streams) refuse the
// file. ID3 tags at the start of audio objects are refused too.
func asfRewriteMedia(j *job, data []byte, frags []asfFragment, streams map[int]asfStream) error {
	groups := map[asfMediaKey][]asfFragment{}
	open := map[[2]uint64]*asfOpen{}
	for _, f := range frags {
		st, ok := streams[f.stream]
		if !ok {
			return fmt.Errorf("%w: ASF payload of stream %d, which has no stream properties", ErrMalformed, f.stream)
		}
		if asfProcessed(st.kind) {
			ok := [2]uint64{uint64(f.stream), f.obj}
			o := open[ok]
			if o == nil {
				o = &asfOpen{}
				open[ok] = o
			}
			if f.off == 0 {
				if o.hasZero {
					o.gen++
					o.hasZero = false
				}
				o.hasZero = true
			}
			k := asfMediaKey{f.stream, f.obj, o.gen}
			groups[k] = append(groups[k], f)
			continue
		}
		if st.kind == "audio" && f.off == 0 && f.n >= 3 && bytes.HasPrefix(data[f.pos:f.pos+f.n], []byte("ID3")) {
			return fmt.Errorf("%w: ID3 tag in an ASF audio object is not handled", ErrUnsupported)
		}
	}
	keys := make([]asfMediaKey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].stream != keys[b].stream {
			return keys[a].stream < keys[b].stream
		}
		if keys[a].obj != keys[b].obj {
			return keys[a].obj < keys[b].obj
		}
		return keys[a].gen < keys[b].gen
	})
	for _, k := range keys {
		if err := j.tick(); err != nil {
			return err
		}
		fs := groups[k]
		kind := streams[k.stream].kind
		// A compressed payload (replicated data length 1) has no size of its own;
		// it belongs to the object its generation started, whose size the other
		// payloads give. The coverage check below confirms the fit.
		size, have := uint64(0), false
		for _, f := range fs {
			switch {
			case f.repl >= 8:
				if have && f.size != size {
					return fmt.Errorf("%w: ASF media object size differs between its payloads", ErrMalformed)
				}
				size, have = f.size, true
			case f.repl == 1:
			default:
				return fmt.Errorf("%w: ASF %s payload without replicated data", ErrUnsupported, kind)
			}
		}
		if !have {
			return fmt.Errorf("%w: ASF %s media object without its size", ErrUnsupported, kind)
		}
		if size > uint64(len(data)) {
			return fmt.Errorf("%w: ASF media object larger than the file", ErrMalformed)
		}
		sort.Slice(fs, func(a, b int) bool { return fs[a].off < fs[b].off })
		next := uint64(0)
		for _, f := range fs {
			if f.off != next {
				return fmt.Errorf("%w: ASF media object has a gap or overlap", ErrUnsupported)
			}
			next += uint64(f.n)
		}
		if next != size {
			return fmt.Errorf("%w: ASF media object is not complete in the file", ErrUnsupported)
		}
		buf := make([]byte, size)
		for _, f := range fs {
			copy(buf[f.off:], data[f.pos:f.pos+f.n])
		}
		if err := asfTransform(j, kind, buf); err != nil {
			return err
		}
		for _, f := range fs {
			copy(data[f.pos:f.pos+f.n], buf[f.off:])
		}
	}
	return nil
}

// asfTransform rewrites one whole media object of a processed kind in place.
func asfTransform(j *job, kind string, buf []byte) error {
	switch kind {
	case "jpeg":
		return jpegZeroInPlace(j, buf)
	case "mpeg4":
		mpeg4ZeroInPlace(j, buf)
		return nil
	case "h264":
		return annexBInPlace(j, buf, codecH264)
	case "hevc":
		return annexBInPlace(j, buf, codecH265)
	}
	return fmt.Errorf("%w: ASF %q frames have no rewrite", ErrUnsupported, kind)
}

// asfDataObject checks the data object at off and returns a copy in which the
// file ID is zeroed, the padding of every packet is zeroed and the payloads of
// the processed streams are rewritten. The data object must fit in the file,
// its reserved bytes must be the specified values, and its packets must be whole
// and match the packet count it declares.
func asfDataObject(j *job, data []byte, off int, maxPkt int, streams map[int]asfStream) ([]byte, uint64, error) {
	if off+50 > len(data) || !bytes.Equal(data[off:off+16], asfObjectGUID("data")) {
		return nil, 0, fmt.Errorf("%w: ASF data object missing", ErrMalformed)
	}
	size, _ := asfReadUint(data, off+16, 8)
	if size < 50 || size > uint64(len(data)-off) {
		return nil, 0, fmt.Errorf("%w: ASF data object runs past the file (truncated)", ErrMalformed)
	}
	obj := append([]byte(nil), data[off:off+int(size)]...)
	if obj[48] != 1 || obj[49] != 1 {
		return nil, 0, fmt.Errorf("%w: ASF data object reserved bytes", ErrMalformed)
	}
	packets, _ := asfReadUint(obj, 40, 8)
	region := len(obj) - 50
	if region%maxPkt != 0 || uint64(region/maxPkt) != packets {
		return nil, 0, fmt.Errorf("%w: ASF data is not the packet count it declares", ErrMalformed)
	}
	copy(obj[24:40], make([]byte, 16))
	j.remove(KindProvenance, "ASF data object: file ID", 1)

	needPayloads := false
	for _, st := range streams {
		if asfProcessed(st.kind) {
			needPayloads = true
		}
	}
	var frags []asfFragment
	zeroed := 0
	for p := 50; p < len(obj); p += maxPkt {
		if err := j.tick(); err != nil {
			return nil, 0, err
		}
		pkt := obj[p : p+maxPkt]
		h, err := asfPacketHeader(pkt)
		if err != nil {
			return nil, 0, err
		}
		for i := h.padStart; i < len(pkt); i++ {
			if pkt[i] != 0 {
				zeroed++
				pkt[i] = 0
			}
		}
		if !needPayloads {
			continue
		}
		ps, err := asfPayloads(pkt, h)
		if err != nil {
			return nil, 0, err
		}
		for _, q := range ps {
			frags = append(frags, asfFragment{stream: q.stream, obj: q.obj, off: q.off, size: q.size,
				repl: q.repl, pos: p + q.pos, n: q.n})
		}
	}
	if zeroed > 0 {
		j.remove(KindPadding, "ASF data packet padding", zeroed)
	}
	if needPayloads {
		if err := asfRewriteMedia(j, obj, frags, streams); err != nil {
			return nil, 0, err
		}
	}
	return obj, packets, nil
}

// asfObjectGUID returns the stored GUID of a known object name.
func asfObjectGUID(name string) []byte {
	for _, o := range asfObjectNames {
		if o.name == name {
			return o.guid[:]
		}
	}
	return nil
}

// annexBInPlace neutralises the SEI units of an Annex B frame in place. A frame
// that does not start with a start code (length-prefixed NAL units) is refused:
// its SEI units would not be found.
func annexBInPlace(j *job, buf []byte, c nalCodec) error {
	if !bytes.HasPrefix(buf, []byte{0, 0, 1}) && !bytes.HasPrefix(buf, []byte{0, 0, 0, 1}) {
		return fmt.Errorf("%w: ASF video frame is not in Annex B form", ErrUnsupported)
	}
	return annexBNeutralise(j, buf, c)
}
