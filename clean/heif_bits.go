package clean

import (
	"fmt"
)

// T.35 user data that a decoder or a display needs (ATSC captions, HDR10+) is
// kept by removableSEI in iso_sei.go, the same rule the MP4 path uses.

// The bitstream filters remove text-carrying metadata from HEVC and AV1 data
// without touching the coded picture. HEVC SEI messages are kept only for the
// payload types that a decoder needs or that describe light and colour; user
// data (ITU-T T.35 and unregistered) and anything unknown are dropped. Filler
// data is dropped. AV1 metadata OBUs are kept for HDR light level, mastering
// display and scalability; ITU-T T.35, timecode and unknown metadata are
// dropped, as are padding OBUs. Every other byte is copied unchanged.

// hevcSEIKeep lists the SEI payload types kept in HEVC: buffering period,
// picture timing, film grain, decoded picture hash, mastering display colour
// volume and content light level.
var hevcSEIKeep = map[uint64]bool{0: true, 1: true, 19: true, 132: true, 137: true, 144: true}

// av1MetadataKeep lists the AV1 metadata types kept: HDR content light level,
// HDR mastering display and scalability.
var av1MetadataKeep = map[uint64]bool{1: true, 2: true, 3: true}

// escapeRBSP inserts emulation prevention bytes where a start code could appear.
func escapeRBSP(b []byte) []byte {
	out := make([]byte, 0, len(b)+8)
	zeros := 0
	for _, c := range b {
		if zeros >= 2 && c <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		out = append(out, c)
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// readFFCoded reads an SEI payload type or size: a run of 0xFF bytes, each
// adding 255, then one byte.
func readFFCoded(rbsp []byte, p int) (uint64, int, error) {
	var v uint64
	for {
		if p >= len(rbsp) {
			return 0, p, fmt.Errorf("%w: SEI header runs past the NAL unit", ErrMalformed)
		}
		c := rbsp[p]
		p++
		v += uint64(c)
		if c != 0xFF {
			return v, p, nil
		}
	}
}

// filterHEVCSEI drops the SEI messages that are not kept. ok is false when
// every message is dropped, so the NAL unit goes too.
func filterHEVCSEI(j *job, nal []byte) ([]byte, error) {
	rbsp := unescapeRBSP(nal[2:])
	if len(rbsp) == 0 || rbsp[len(rbsp)-1] != 0x80 {
		return nil, fmt.Errorf("%w: SEI NAL unit has no trailing bits", ErrMalformed)
	}
	body := rbsp[:len(rbsp)-1]
	var kept []byte
	dropped := 0
	p := 0
	for p < len(body) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		start := p
		typ, q, err := readFFCoded(body, p)
		if err != nil {
			return nil, err
		}
		size, q, err := readFFCoded(body, q)
		if err != nil {
			return nil, err
		}
		if uint64(len(body)-q) < size {
			return nil, fmt.Errorf("%w: SEI payload runs past the NAL unit", ErrMalformed)
		}
		end := q + int(size)
		switch {
		case typ == 5 || (typ == 4 && removableSEI(4, body[q:end])):
			j.remove(KindUserData, fmt.Sprintf("HEVC SEI user data (payload type %d)", typ), 1)
			dropped++
		case !hevcSEIKeep[typ]:
			j.remove(KindUnknownBlock, fmt.Sprintf("HEVC SEI payload type %d", typ), 1)
			dropped++
		default:
			kept = append(kept, body[start:end]...)
			j.keep(KindStructure, "HEVC SEI message kept (decoder or display data)", 1)
		}
		p = end
	}
	if dropped == 0 {
		return nal, nil
	}
	if len(kept) == 0 {
		return nil, nil
	}
	out := append([]byte{}, nal[:2]...)
	out = append(out, escapeRBSP(append(kept, 0x80))...)
	return out, nil
}

// filterHEVCNAL decides what happens to one NAL unit: filler data is dropped,
// SEI is filtered, anything else is kept as it is. A nil result means drop.
func filterHEVCNAL(j *job, nal []byte) ([]byte, error) {
	if len(nal) < 2 {
		return nil, fmt.Errorf("%w: NAL unit shorter than its header", ErrMalformed)
	}
	typ := (nal[0] >> 1) & 0x3F
	switch {
	case typ <= 21 || (typ >= 32 && typ <= 34):
		return nal, nil // slices and parameter sets
	case typ == 35 && len(nal) == 3, (typ == 36 || typ == 37) && len(nal) == 2:
		return nal, nil // access unit delimiter (one byte), end of sequence and stream (empty)
	case typ == 38:
		j.remove(KindPadding, "HEVC filler data NAL unit", 1)
		return nil, nil
	case typ == 39 || typ == 40:
		return filterHEVCSEI(j, nal)
	}
	// Reserved and unspecified types: decoders ignore them, and their content
	// is unknown, so they are dropped.
	j.remove(KindUnknownBlock, fmt.Sprintf("HEVC NAL unit of reserved type %d", typ), 1)
	return nil, nil
}

// heifLengthPrefixed reads a big-endian length field of n bytes (1, 2 or 4).
func heifLengthPrefixed(b []byte, n int) (int, bool) {
	if len(b) < n {
		return 0, false
	}
	v := 0
	for i := 0; i < n; i++ {
		v = v<<8 | int(b[i])
	}
	return v, true
}

// filterHEVCUnits filters a length-prefixed HEVC item: every NAL unit is passed
// to filterHEVCNAL, and lengths are rewritten to match.
func filterHEVCUnits(j *job, data []byte, lenSize int) ([]byte, error) {
	if lenSize != 1 && lenSize != 2 && lenSize != 4 {
		return nil, fmt.Errorf("%w: HEVC length size %d", ErrMalformed, lenSize)
	}
	out := make([]byte, 0, len(data))
	p := 0
	for p < len(data) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		n, ok := heifLengthPrefixed(data[p:], lenSize)
		if !ok {
			return nil, fmt.Errorf("%w: HEVC NAL length runs past the item", ErrMalformed)
		}
		p += lenSize
		if n < 2 || n > len(data)-p {
			return nil, fmt.Errorf("%w: HEVC NAL unit length %d", ErrMalformed, n)
		}
		kept, err := filterHEVCNAL(j, data[p:p+n])
		if err != nil {
			return nil, err
		}
		p += n
		if kept == nil {
			continue
		}
		if len(kept) >= 1<<(8*lenSize) {
			return nil, fmt.Errorf("%w: filtered HEVC NAL unit is too long for its length field", ErrLimit)
		}
		for i := lenSize - 1; i >= 0; i-- {
			out = append(out, byte(len(kept)>>(8*i)))
		}
		out = append(out, kept...)
	}
	return out, nil
}

// filterHVCC filters the NAL arrays of an hvcC property body and returns the
// NAL length size from it. Arrays keep their type and completeness flag; SEI
// and filler NAL units inside them are filtered like those in the item.
func filterHVCC(j *job, body []byte) ([]byte, int, error) {
	if len(body) < 23 {
		return nil, 0, fmt.Errorf("%w: short hvcC", ErrMalformed)
	}
	lenSize := int(body[21]&3) + 1
	count := int(body[22])
	out := append([]byte{}, body[:22]...)
	kept := 0
	var arrays []byte
	p := 23
	for i := 0; i < count; i++ {
		if len(body)-p < 3 {
			return nil, 0, fmt.Errorf("%w: hvcC array header runs past the box", ErrMalformed)
		}
		head := body[p]
		n := int(body[p+1])<<8 | int(body[p+2])
		p += 3
		var entries []byte
		nals := 0
		for k := 0; k < n; k++ {
			if len(body)-p < 2 {
				return nil, 0, fmt.Errorf("%w: hvcC NAL length runs past the box", ErrMalformed)
			}
			l := int(body[p])<<8 | int(body[p+1])
			p += 2
			if l < 2 || l > len(body)-p {
				return nil, 0, fmt.Errorf("%w: hvcC NAL unit length %d", ErrMalformed, l)
			}
			nal, err := filterHEVCNAL(j, body[p:p+l])
			if err != nil {
				return nil, 0, err
			}
			p += l
			if nal == nil {
				continue
			}
			entries = append(entries, byte(len(nal)>>8), byte(len(nal)))
			entries = append(entries, nal...)
			nals++
		}
		if nals == 0 {
			continue
		}
		arrays = append(arrays, head, byte(nals>>8), byte(nals))
		arrays = append(arrays, entries...)
		kept++
	}
	if p != len(body) {
		return nil, 0, fmt.Errorf("%w: hvcC has bytes after its arrays", ErrMalformed)
	}
	out = append(out, byte(kept))
	out = append(out, arrays...)
	return out, lenSize, nil
}

// av1OBUKeep reports whether an AV1 OBU is kept. It also names the reason it is
// dropped, for the report.
func av1OBUKeep(j *job, typ uint8, payload []byte) (bool, error) {
	switch typ {
	case 1, 2, 3, 4, 6, 7, 8:
		return true, nil
	case 5:
		mt, _, err := readLEB128(payload)
		if err != nil {
			return false, err
		}
		switch {
		case av1MetadataKeep[mt]:
			return true, nil
		case mt == 4:
			j.remove(KindUserData, "AV1 metadata OBU (ITU-T T.35 user data)", 1)
		case mt == 5:
			j.remove(KindDates, "AV1 metadata OBU (timecode)", 1)
		default:
			j.remove(KindUnknownBlock, fmt.Sprintf("AV1 metadata OBU (type %d)", mt), 1)
		}
		return false, nil
	case 15:
		j.remove(KindPadding, "AV1 padding OBU", 1)
		return false, nil
	}
	j.remove(KindUnknownBlock, fmt.Sprintf("AV1 OBU type %d", typ), 1)
	return false, nil
}

// readLEB128 reads an unsigned LEB128 value and returns it with its length.
func readLEB128(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < 8 && i < len(b); i++ {
		v |= uint64(b[i]&0x7F) << (7 * i)
		if b[i]&0x80 == 0 {
			return v, i + 1, nil
		}
	}
	return 0, 0, fmt.Errorf("%w: bad LEB128 value", ErrMalformed)
}

// filterAV1OBUs keeps the OBUs that pass av1OBUKeep, copying each kept OBU
// byte for byte. Every OBU must parse to the end of the stream.
func filterAV1OBUs(j *job, data []byte) ([]byte, error) {
	out := make([]byte, 0, len(data))
	p := 0
	for p < len(data) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		hdr := data[p]
		if hdr&0x80 != 0 {
			return nil, fmt.Errorf("%w: AV1 OBU forbidden bit is set", ErrMalformed)
		}
		typ := (hdr >> 3) & 0xF
		hdrLen := 1
		if hdr&0x04 != 0 {
			hdrLen = 2
		}
		if len(data)-p < hdrLen {
			return nil, fmt.Errorf("%w: AV1 OBU header runs past the item", ErrMalformed)
		}
		var total int
		var payload []byte
		if hdr&0x02 != 0 {
			size, n, err := readLEB128(data[p+hdrLen:])
			if err != nil {
				return nil, err
			}
			start := p + hdrLen + n
			if size > uint64(len(data)-start) {
				return nil, fmt.Errorf("%w: AV1 OBU size runs past the item", ErrMalformed)
			}
			total = start + int(size) - p
			payload = data[start : start+int(size)]
		} else {
			total = len(data) - p
			payload = data[p+hdrLen:]
		}
		keep, err := av1OBUKeep(j, typ, payload)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, data[p:p+total]...)
		}
		p += total
	}
	return out, nil
}
