package clean

import (
	"encoding/binary"
	"fmt"
)

// Encoders write their settings and cameras write telemetry into SEI messages of
// H.264 and H.265 video. The cleaner neutralises those messages without changing
// any length: a NAL unit whose messages are all removable becomes a filler data
// NAL unit of the same length (filler bytes are 0xFF and a final 0x80, which the
// decoder ignores). A NAL unit that also holds messages the picture needs is kept
// and listed as Kept.

// nalCodec is the video codec whose NAL units a sample holds.
type nalCodec int

const (
	codecNone nalCodec = iota
	codecH264
	codecH265
)

// codecForEntry maps a visual sample entry type to its codec. Other entries have
// no length-prefixed NAL units the cleaner knows.
func codecForEntry(entry string) nalCodec {
	switch entry {
	case "avc1", "avc3":
		return codecH264
	case "hvc1", "hev1":
		return codecH265
	}
	return codecNone
}

// nalHeaderLen is the length of a NAL unit header for the codec.
func nalHeaderLen(c nalCodec) int {
	if c == codecH265 {
		return 2
	}
	return 1
}

// nalIsSEI reports whether a NAL unit is an SEI unit for the codec.
func nalIsSEI(c nalCodec, nal []byte) bool {
	switch c {
	case codecH264:
		return len(nal) >= 1 && nal[0]&0x1F == 6
	case codecH265:
		if len(nal) < 2 {
			return false
		}
		t := (nal[0] >> 1) & 0x3F
		return t == 39 || t == 40
	}
	return false
}

// unescapeRBSP removes emulation prevention bytes (a 0x03 after two zero bytes),
// so SEI payload sizes can be read as the standard defines them.
func unescapeRBSP(p []byte) []byte {
	out := make([]byte, 0, len(p))
	zeros := 0
	for _, b := range p {
		if zeros >= 2 && b == 3 {
			zeros = 0
			continue
		}
		out = append(out, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// seiValue reads an SEI payload type or size: a run of 0xFF bytes and a final byte.
func seiValue(rbsp []byte, pos *int) (int, error) {
	v := 0
	for {
		if *pos >= len(rbsp) {
			return 0, fmt.Errorf("%w: SEI message header runs past the NAL unit", ErrMalformed)
		}
		b := rbsp[*pos]
		*pos++
		v += int(b)
		if b != 0xFF {
			return v, nil
		}
	}
}

// removableSEI reports whether an SEI message holds only data the picture does
// not need. user_data_unregistered (payload type 5) is removable. A user data
// registered message (type 4, ITU-T T.35) is removable unless it is ATSC captions
// (country 0xB5, provider 0x0031) or HDR10+ metadata (country 0xB5, provider 0x003C).
func removableSEI(typ int, payload []byte) bool {
	switch typ {
	case 5:
		return true
	case 4:
		if len(payload) >= 3 && payload[0] == 0xB5 {
			provider := binary.BigEndian.Uint16(payload[1:3])
			if provider == 0x0031 || provider == 0x003C {
				return false
			}
		}
		return true
	}
	return false
}

// seiCount is what one SEI NAL unit holds: messages that are removed and messages
// that are kept, and whether the unit was replaced by filler.
type seiCount struct {
	removed, kept int
	replaced      bool
}

// neutraliseSEI handles one SEI NAL unit in place. It is replaced by filler when
// all its messages are removable; otherwise it is left as it is. The NAL length
// never changes.
func neutraliseSEI(c nalCodec, nal []byte) (seiCount, error) {
	var n seiCount
	hdr := nalHeaderLen(c)
	rbsp := unescapeRBSP(nal[hdr:])
	pos := 0
	for pos < len(rbsp) {
		if pos == len(rbsp)-1 && rbsp[pos] == 0x80 {
			break
		}
		typ, err := seiValue(rbsp, &pos)
		if err != nil {
			return n, err
		}
		size, err := seiValue(rbsp, &pos)
		if err != nil {
			return n, err
		}
		if size > len(rbsp)-pos {
			return n, fmt.Errorf("%w: SEI message runs past the NAL unit", ErrMalformed)
		}
		if removableSEI(typ, rbsp[pos:pos+size]) {
			n.removed++
		} else {
			n.kept++
		}
		pos += size
	}
	if n.removed == 0 || n.kept > 0 {
		return n, nil
	}
	// Filler data NAL units: H.264 type 12 (header 0x0C); H.265 type 38 (0x4C 0x01).
	if c == codecH265 {
		nal[0], nal[1] = 0x4C, 0x01
	} else {
		nal[0] = 0x0C
	}
	for i := hdr; i < len(nal)-1; i++ {
		nal[i] = 0xFF
	}
	nal[len(nal)-1] = 0x80
	n.replaced = true
	return n, nil
}

// neutraliseSamples walks the length-prefixed NAL units of each sample in seg and
// neutralises the SEI units. sizes are the sample sizes of seg, in order.
func neutraliseSamples(j *job, seg []byte, sizes []uint64, c nalCodec, lengthSize int) error {
	pos := 0
	for _, s := range sizes {
		if s > uint64(len(seg)-pos) {
			return fmt.Errorf("%w: sample runs past its chunk", ErrMalformed)
		}
		sample := seg[pos : pos+int(s)]
		off := 0
		for off < len(sample) {
			if err := j.tick(); err != nil {
				return err
			}
			if lengthSize > len(sample)-off {
				return fmt.Errorf("%w: NAL unit length runs past the sample", ErrMalformed)
			}
			l := 0
			for i := 0; i < lengthSize; i++ {
				l = l<<8 | int(sample[off+i])
			}
			off += lengthSize
			if l > len(sample)-off {
				return fmt.Errorf("%w: NAL unit runs past the sample", ErrMalformed)
			}
			nal := sample[off : off+l]
			off += l
			if l == 0 || !nalIsSEI(c, nal) {
				continue
			}
			if err := reportSEI(j, c, nal); err != nil {
				return err
			}
		}
		pos += int(s)
	}
	return nil
}

// reportSEI neutralises one SEI unit and records the messages it removed or kept.
func reportSEI(j *job, c nalCodec, nal []byte) error {
	n, err := neutraliseSEI(c, nal)
	if err != nil {
		return err
	}
	// A unit that is replaced by filler is removed. A unit with messages the
	// picture needs stays as it is, so its user data is kept and listed as kept.
	if n.replaced {
		j.remove(KindEncoder, seiLocation(c, true), n.removed)
	} else if n.removed > 0 {
		j.keep(KindEncoder, seiLocation(c, false), n.removed)
	}
	if n.kept > 0 {
		j.keep(KindStructure, "SEI messages the picture or captions need (kept)", n.kept)
	}
	return nil
}

// seiLocation names the finding for a neutralised SEI.
func seiLocation(c nalCodec, replaced bool) string {
	name := "H.264"
	if c == codecH265 {
		name = "H.265"
	}
	if replaced {
		return name + " SEI user data (encoder settings or telemetry), replaced by filler"
	}
	return name + " SEI user data (encoder settings or telemetry), kept in a NAL unit with other messages"
}

// neutraliseParameterArrays handles the SEI units stored in an avcC or hvcC box.
// The box is inside the sample entry copy, so the change is made in place.
func neutraliseParameterArrays(j *job, entry []byte, box isoBox, c nalCodec) error {
	p := box.payload(entry)
	read := func(at int) (int, error) {
		if at < 0 || at+2 > len(p) {
			return 0, fmt.Errorf("%w: parameter set runs past %s", ErrMalformed, box.typ)
		}
		return int(binary.BigEndian.Uint16(p[at:])), nil
	}
	visit := func(at int) (int, error) {
		l, err := read(at)
		if err != nil {
			return 0, err
		}
		if at+2+l > len(p) {
			return 0, fmt.Errorf("%w: parameter set runs past %s", ErrMalformed, box.typ)
		}
		nal := p[at+2 : at+2+l]
		if nalIsSEI(c, nal) {
			if err := reportSEI(j, c, nal); err != nil {
				return 0, err
			}
		}
		return at + 2 + l, nil
	}
	pos := 0
	if box.typ == "avcC" {
		// Header of six bytes, then SPS count (low 5 bits) and the SPS units,
		// then the PPS count and the PPS units.
		if len(p) < 6 {
			return fmt.Errorf("%w: short avcC", ErrMalformed)
		}
		pos = 6
		for i := 0; i < int(p[5]&0x1F); i++ {
			var err error
			if pos, err = visit(pos); err != nil {
				return err
			}
		}
		if pos >= len(p) {
			return fmt.Errorf("%w: short avcC", ErrMalformed)
		}
		ppsCount := int(p[pos])
		pos++
		for i := 0; i < ppsCount; i++ {
			var err error
			if pos, err = visit(pos); err != nil {
				return err
			}
		}
		return nil
	}
	// hvcC: 22 fixed bytes, the array count, then arrays of NAL units.
	if len(p) < 23 {
		return fmt.Errorf("%w: short hvcC", ErrMalformed)
	}
	pos = 23
	for a := 0; a < int(p[22]); a++ {
		if pos+3 > len(p) {
			return fmt.Errorf("%w: short hvcC array", ErrMalformed)
		}
		n := int(binary.BigEndian.Uint16(p[pos+1:]))
		pos += 3
		for i := 0; i < n; i++ {
			var err error
			if pos, err = visit(pos); err != nil {
				return err
			}
		}
	}
	return nil
}
