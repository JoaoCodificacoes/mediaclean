package clean

import (
	"encoding/binary"
	"fmt"
)

// JPEG 2000 codestream (ISO/IEC 15444-1 Annex A), as it is in a JP2 file's 'jp2c'
// box or as a raw .j2k / .j2c file. A codestream is marker segments: a 2-byte
// marker, and for most markers a 2-byte length that counts itself. The main header
// runs to the first start-of-tile-part (SOT); each tile-part has its own header
// and then its data (from SOD up to the end of the tile-part, given by Psot). The
// codestream ends with the end-of-codestream marker (EOC).
//
// The cleaner drops every COM marker (a comment) in the main header and in the
// tile-part headers. Packet data is never parsed, so it is copied as it is. A
// tile-part whose length changes gets a new Psot, and each TLM entry that names
// its length is set to the new length, in tile-part order. PLT and PLM give packet
// lengths, which do not change, so they are kept as they are. Bytes after EOC are
// dropped and reported.

const (
	j2kSOC = 0xFF4F
	j2kSOT = 0xFF90
	j2kSOD = 0xFF93
	j2kEOC = 0xFFD9
	j2kSIZ = 0xFF51
	j2kCOM = 0xFF64
	j2kTLM = 0xFF55
)

// j2kMainKept lists the markers the main header may keep (COM is handled apart).
var j2kMainKept = []uint16{0xFF51, 0xFF52, 0xFF53, 0xFF55, 0xFF57, 0xFF5C, 0xFF5D, 0xFF5E, 0xFF5F, 0xFF60, 0xFF63}

// j2kTileKept lists the markers a tile-part header may keep (COM is handled apart).
var j2kTileKept = []uint16{0xFF52, 0xFF53, 0xFF58, 0xFF5C, 0xFF5D, 0xFF5E, 0xFF5F, 0xFF61}

func j2kIn(list []uint16, m uint16) bool {
	for _, v := range list {
		if v == m {
			return true
		}
	}
	return false
}

// j2kSegment returns the marker segment at p (marker, length and body) and the
// index after it. It must end by limit.
func j2kSegment(cs []byte, p, limit int) ([]byte, int, error) {
	if p+4 > limit {
		return nil, 0, fmt.Errorf("%w: JPEG 2000 marker segment is cut off", ErrMalformed)
	}
	l := int(binary.BigEndian.Uint16(cs[p+2:]))
	if l < 2 || p+2+l > limit {
		return nil, 0, fmt.Errorf("%w: JPEG 2000 marker segment length is wrong", ErrMalformed)
	}
	return cs[p : p+2+l], p + 2 + l, nil
}

// cleanJ2KCodestream rewrites a codestream without its comments. The input is the
// codestream only (the 'jp2c' body, or a whole raw file).
func cleanJ2KCodestream(j *job, cs []byte) ([]byte, error) {
	if len(cs) < 4 || binary.BigEndian.Uint16(cs) != j2kSOC {
		return nil, fmt.Errorf("%w: JPEG 2000 codestream does not start with SOC", ErrMalformed)
	}
	if binary.BigEndian.Uint16(cs[2:]) != j2kSIZ {
		return nil, fmt.Errorf("%w: JPEG 2000 codestream SIZ marker is not first", ErrMalformed)
	}
	var main []byte
	var tlmAt []int // offsets in main of each TLM segment
	p := 2
	for {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if p+2 > len(cs) {
			return nil, fmt.Errorf("%w: JPEG 2000 main header has no tile-part", ErrMalformed)
		}
		m := binary.BigEndian.Uint16(cs[p:])
		if m == j2kSOT {
			break
		}
		if m == j2kCOM {
			_, next, err := j2kSegment(cs, p, len(cs))
			if err != nil {
				return nil, err
			}
			j.remove(KindComment, "JPEG 2000 comment marker (COM) in the main header", 1)
			p = next
			continue
		}
		if !j2kIn(j2kMainKept, m) {
			return nil, fmt.Errorf("%w: JPEG 2000 main header marker 0x%04X is not on the allow-list", ErrUnsupported, m)
		}
		seg, next, err := j2kSegment(cs, p, len(cs))
		if err != nil {
			return nil, err
		}
		if m == j2kTLM {
			tlmAt = append(tlmAt, len(main))
		}
		main = append(main, seg...)
		p = next
	}

	tiles, parts, eocAt, err := j2kTileParts(j, cs, p)
	if err != nil {
		return nil, err
	}
	if eocAt+2 < len(cs) {
		j.remove(KindTrailing, "bytes after the JPEG 2000 end-of-codestream marker", len(cs)-eocAt-2)
	}
	if err := j2kPatchTLM(main, tlmAt, parts); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(cs))
	out = append(out, cs[:2]...)
	out = append(out, main...)
	out = append(out, tiles...)
	out = append(out, 0xFF, 0xD9)
	return out, nil
}

// j2kTilePart is the Isot and the new tile-part length of one tile-part, in order.
type j2kTilePart struct {
	isot   uint16
	length int
}

// j2kTileParts rewrites every tile-part from p to the EOC marker. It returns the
// rewritten bytes, the tile-parts in order, and the offset of the EOC marker.
func j2kTileParts(j *job, cs []byte, p int) ([]byte, []j2kTilePart, int, error) {
	var out []byte
	var parts []j2kTilePart
	for {
		if err := j.tick(); err != nil {
			return nil, nil, 0, err
		}
		if p+2 > len(cs) {
			return nil, nil, 0, fmt.Errorf("%w: JPEG 2000 codestream has no end-of-codestream marker", ErrMalformed)
		}
		if binary.BigEndian.Uint16(cs[p:]) == j2kEOC {
			if len(parts) == 0 {
				return nil, nil, 0, fmt.Errorf("%w: JPEG 2000 codestream has no tile-part", ErrMalformed)
			}
			return out, parts, p, nil
		}
		if binary.BigEndian.Uint16(cs[p:]) != j2kSOT || p+12 > len(cs) {
			return nil, nil, 0, fmt.Errorf("%w: JPEG 2000 tile-part does not start with SOT", ErrMalformed)
		}
		if binary.BigEndian.Uint16(cs[p+2:]) != 10 {
			return nil, nil, 0, fmt.Errorf("%w: JPEG 2000 SOT length is not 10", ErrMalformed)
		}
		isot := binary.BigEndian.Uint16(cs[p+4:])
		psot := int(binary.BigEndian.Uint32(cs[p+6:]))
		end := p + psot
		last := psot == 0
		if last {
			// Psot 0: the tile-part runs to the EOC marker that ends the codestream.
			if len(cs) < 2 || binary.BigEndian.Uint16(cs[len(cs)-2:]) != j2kEOC {
				return nil, nil, 0, fmt.Errorf("%w: JPEG 2000 codestream does not end with EOC", ErrMalformed)
			}
			end = len(cs) - 2
		}
		if psot != 0 && (psot < 14 || end > len(cs)) {
			return nil, nil, 0, fmt.Errorf("%w: JPEG 2000 tile-part length is wrong", ErrMalformed)
		}
		hdr, q, err := j2kTileHeader(j, cs, p+12, end)
		if err != nil {
			return nil, nil, 0, err
		}
		part := make([]byte, 0, end-p)
		part = append(part, 0xFF, 0x90, 0, 10)
		part = append(part, cs[p+4:p+6]...)
		part = append(part, 0, 0, 0, 0) // Psot, set below
		part = append(part, cs[p+10:p+12]...)
		part = append(part, hdr...)
		part = append(part, 0xFF, 0x93)
		part = append(part, cs[q:end]...)
		if !last {
			binary.BigEndian.PutUint32(part[6:], uint32(len(part)))
		}
		out = append(out, part...)
		parts = append(parts, j2kTilePart{isot: isot, length: len(part)})
		p = end
	}
}

// j2kTileHeader copies the tile-part header markers from p up to SOD and returns
// them with the index after SOD. COM markers are dropped.
func j2kTileHeader(j *job, cs []byte, p, end int) ([]byte, int, error) {
	var hdr []byte
	for {
		if err := j.tick(); err != nil {
			return nil, 0, err
		}
		if p+2 > end {
			return nil, 0, fmt.Errorf("%w: JPEG 2000 tile-part has no SOD marker", ErrMalformed)
		}
		m := binary.BigEndian.Uint16(cs[p:])
		if m == j2kSOD {
			return hdr, p + 2, nil
		}
		if m == j2kCOM {
			_, next, err := j2kSegment(cs, p, end)
			if err != nil {
				return nil, 0, err
			}
			j.remove(KindComment, "JPEG 2000 comment marker (COM) in a tile-part header", 1)
			p = next
			continue
		}
		if !j2kIn(j2kTileKept, m) {
			return nil, 0, fmt.Errorf("%w: JPEG 2000 tile-part marker 0x%04X is not on the allow-list", ErrUnsupported, m)
		}
		seg, next, err := j2kSegment(cs, p, end)
		if err != nil {
			return nil, 0, err
		}
		hdr = append(hdr, seg...)
		p = next
	}
}

// j2kPatchTLM sets each TLM entry's length to the new length of its tile-part. The
// entries are in tile-part order, and the count must match exactly. An entry
// without a tile index (ST 0) is left as it is; otherwise the index is checked.
func j2kPatchTLM(main []byte, tlmAt []int, parts []j2kTilePart) error {
	k := 0
	for _, off := range tlmAt {
		if off+6 > len(main) {
			return fmt.Errorf("%w: JPEG 2000 TLM marker is cut off", ErrMalformed)
		}
		lmar := int(binary.BigEndian.Uint16(main[off+2:]))
		stlm := main[off+5]
		st := int(stlm>>4) & 3
		spLong := stlm&0x40 != 0
		pl := 2
		if spLong {
			pl = 4
		}
		entry := st + pl
		body := lmar - 4
		if lmar < 4 || entry == 0 || body%entry != 0 {
			return fmt.Errorf("%w: JPEG 2000 TLM marker entries do not fit", ErrMalformed)
		}
		for e := 0; e < body/entry; e++ {
			if k >= len(parts) {
				return fmt.Errorf("%w: JPEG 2000 TLM lists more tile-parts than the codestream has", ErrMalformed)
			}
			at := off + 6 + e*entry
			if st > 0 {
				if st == 1 && parts[k].isot > 0xFF {
					return fmt.Errorf("%w: JPEG 2000 tile index does not fit its TLM field", ErrUnsupported)
				}
				if st == 1 {
					main[at] = byte(parts[k].isot)
				} else {
					binary.BigEndian.PutUint16(main[at:], parts[k].isot)
				}
			}
			ptlm := at + st
			if spLong {
				if parts[k].length > 0xFFFFFFFF {
					return fmt.Errorf("%w: JPEG 2000 tile-part too long for its TLM field", ErrLimit)
				}
				binary.BigEndian.PutUint32(main[ptlm:], uint32(parts[k].length))
			} else {
				if parts[k].length > 0xFFFF {
					return fmt.Errorf("%w: JPEG 2000 tile-part too long for its TLM field", ErrUnsupported)
				}
				binary.BigEndian.PutUint16(main[ptlm:], uint16(parts[k].length))
			}
			k++
		}
	}
	if k != len(parts) && len(tlmAt) > 0 {
		return fmt.Errorf("%w: JPEG 2000 TLM lists %d tile-parts, the codestream has %d", ErrMalformed, k, len(parts))
	}
	return nil
}
