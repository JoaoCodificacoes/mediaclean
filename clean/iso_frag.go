package clean

import (
	"encoding/binary"
	"fmt"
)

// Fragmented files (moof and mdat pairs, DASH and phone recordings) are cleaned
// by allow-list. A moof keeps only mfhd and traf; a traf keeps tfhd, tfdt, trun,
// sbgp, sgpd and subs. Auxiliary data (saiz, saio, senc) is removed: its offsets
// would point into the old layout. Every sample is found through the data offsets
// of its trun, so those offsets are rewritten to the new position of the sample.
// An absolute base offset (tfhd) is rewritten the same way.
//
// The offsets are fixed-width fields, so writing new values does not change any
// box size. Positions are therefore known once every box is rebuilt.

// fragPatchKind says how a patched offset field is computed.
type fragPatchKind int

const (
	patchBase    fragPatchKind = iota // tfhd base_data_offset: the new absolute position of the old base
	patchRelMoof                      // trun data_offset from the moof start (default-base-is-moof)
	patchRelBase                      // trun data_offset from an absolute tfhd base
)

// fragPatch is one offset field inside a rebuilt box. at is its byte offset
// inside the piece, base and rel are the old absolute base and the old relative
// offset.
type fragPatch struct {
	at   int
	kind fragPatchKind
	base int64
	rel  int64
}

// fragPiece is one top-level box of a fragmented file, in its output form.
// oldStart and oldEnd locate the box in the input; newStart is set when the
// output is laid out.
type fragPiece struct {
	typ      string // "moof" or "mdat"
	oldStart int
	oldEnd   int
	newStart int
	bytes    []byte
	patches  []fragPatch
}

// fragmentPieces rebuilds the top-level boxes after the moov, in order. The moov
// is rebuilt by the caller. Boxes the cleaner does not keep are removed and
// reported.
func fragmentPieces(j *job, data []byte, top []isoBox) ([]fragPiece, error) {
	var pieces []fragPiece
	for _, b := range top {
		if err := j.tick(); err != nil {
			return nil, err
		}
		switch b.typ {
		case "ftyp", "moov":
		case "moof":
			p, err := rebuildMoof(j, data, b)
			if err != nil {
				return nil, err
			}
			pieces = append(pieces, p)
		case "mdat":
			pieces = append(pieces, fragPiece{typ: "mdat", oldStart: b.start, oldEnd: b.end,
				bytes: append([]byte(nil), data[b.start:b.end]...)})
		case "free", "skip", "wide":
			j.remove(KindPadding, "top-level "+b.typ+" box", 1)
		case "uuid":
			j.remove(KindXMP, "top-level uuid box (usually XMP)", 1)
		case "sidx", "mfra", "meta", "pdin", "styp":
			j.remove(KindProvenance, "top-level "+b.typ+" box (index or metadata)", 1)
		default:
			j.remove(KindUnknownBlock, "top-level "+b.typ+" box", 1)
		}
	}
	return pieces, nil
}

// rebuildMoof writes a moof with only its allowed children. Its patches are
// relative to the start of the moof.
func rebuildMoof(j *job, data []byte, moof isoBox) (fragPiece, error) {
	if moof.hdr != 8 {
		return fragPiece{}, fmt.Errorf("%w: moof with a 64-bit size", ErrUnsupported)
	}
	kids, err := parseBoxes(j, data, moof.start+moof.hdr, moof.end, 1)
	if err != nil {
		return fragPiece{}, err
	}
	var body []byte
	var patches []fragPatch
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return fragPiece{}, err
		}
		switch k.typ {
		case "mfhd":
			body = append(body, data[k.start:k.end]...)
		case "traf":
			tb, tp, err := rebuildTraf(j, data, k)
			if err != nil {
				return fragPiece{}, err
			}
			// tp is relative to the traf payload: add the moof header, the
			// bytes before this traf, and the traf header.
			for _, p := range tp {
				p.at += 8 + len(body) + 8
				patches = append(patches, p)
			}
			body = append(body, tb...)
		default:
			j.remove(KindUnknownBlock, "moof child "+k.typ, 1)
		}
	}
	return fragPiece{typ: "moof", oldStart: moof.start, oldEnd: moof.end,
		bytes: appendBox(nil, "moof", body), patches: patches}, nil
}

// rebuildTraf writes a traf with its allowed children. Offsets it contains are
// returned as patches relative to the start of the traf.
func rebuildTraf(j *job, data []byte, traf isoBox) ([]byte, []fragPatch, error) {
	if traf.hdr != 8 {
		return nil, nil, fmt.Errorf("%w: traf with a 64-bit size", ErrUnsupported)
	}
	kids, err := parseBoxes(j, data, traf.start+traf.hdr, traf.end, 2)
	if err != nil {
		return nil, nil, err
	}
	tfhd, ok := findBox(kids, "tfhd")
	if !ok {
		return nil, nil, fmt.Errorf("%w: traf has no tfhd", ErrMalformed)
	}
	tp := tfhd.payload(data)
	if len(tp) < 8 {
		return nil, nil, fmt.Errorf("%w: short tfhd", ErrMalformed)
	}
	flags := be32(tp, 0) & 0xFFFFFF
	absBase := flags&0x000001 != 0
	defMoof := flags&0x020000 != 0
	var base int64
	if absBase {
		if len(tp) < 16 {
			return nil, nil, fmt.Errorf("%w: short tfhd", ErrMalformed)
		}
		base = int64(binary.BigEndian.Uint64(tp[8:16]))
	}
	var out []byte
	var patches []fragPatch
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return nil, nil, err
		}
		switch k.typ {
		case "tfhd":
			start := len(out)
			out = append(out, data[k.start:k.end]...)
			if absBase {
				patches = append(patches, fragPatch{at: start + 8 + 8, kind: patchBase, base: base})
			}
		case "tfdt", "sbgp", "sgpd", "subs":
			out = append(out, data[k.start:k.end]...)
		case "trun":
			tr := k.payload(data)
			if len(tr) < 8 {
				return nil, nil, fmt.Errorf("%w: short trun", ErrMalformed)
			}
			start := len(out)
			out = append(out, data[k.start:k.end]...)
			if be32(tr, 0)&1 == 0 {
				continue
			}
			if len(tr) < 12 {
				return nil, nil, fmt.Errorf("%w: short trun", ErrMalformed)
			}
			rel := int64(int32(be32(tr, 8)))
			at := start + 8 + 8
			switch {
			case absBase:
				patches = append(patches, fragPatch{at: at, kind: patchRelBase, base: base, rel: rel})
			case defMoof:
				patches = append(patches, fragPatch{at: at, kind: patchRelMoof, rel: rel})
			default:
				return nil, nil, fmt.Errorf("%w: fragment offsets are not relative to the moof", ErrUnsupported)
			}
		case "saiz", "saio", "senc":
			j.remove(KindUnknownBlock, "fragment auxiliary data "+k.typ+" (its offsets would break)", 1)
		default:
			j.remove(KindUnknownBlock, "traf child "+k.typ, 1)
		}
	}
	return appendBox(nil, "traf", out), patches, nil
}

// assembleFragmented lays out ftyp, the moov and the pieces, then writes the
// rewritten offsets. A sample that an offset names but that is not in a kept
// mdat (or at a kept moof start) is malformed, and the file is refused.
func assembleFragmented(ftyp, moov []byte, pieces []fragPiece) ([]byte, error) {
	type span struct {
		oldStart, oldEnd, newStart int
		isMoof                     bool
	}
	pos := len(ftyp) + len(moov)
	var spans []span
	for i := range pieces {
		p := &pieces[i]
		p.newStart = pos
		spans = append(spans, span{oldStart: p.oldStart, oldEnd: p.oldEnd, newStart: pos, isMoof: p.typ == "moof"})
		pos += len(p.bytes)
	}
	mapOld := func(old int64) (int64, error) {
		for _, s := range spans {
			if s.isMoof {
				if old == int64(s.oldStart) {
					return int64(s.newStart), nil
				}
				continue
			}
			if old >= int64(s.oldStart) && old < int64(s.oldEnd) {
				return int64(s.newStart) + old - int64(s.oldStart), nil
			}
		}
		return 0, fmt.Errorf("%w: fragment data is outside the kept boxes", ErrMalformed)
	}
	for i := range pieces {
		p := &pieces[i]
		for _, fp := range p.patches {
			if err := writePatch(p, fp, mapOld); err != nil {
				return nil, err
			}
		}
	}
	out := make([]byte, 0, pos)
	out = append(out, ftyp...)
	out = append(out, moov...)
	for _, p := range pieces {
		out = append(out, p.bytes...)
	}
	return out, nil
}

// writePatch computes one offset from the old file and writes it into the piece.
func writePatch(p *fragPiece, fp fragPatch, mapOld func(int64) (int64, error)) error {
	var width int
	var value int64
	switch fp.kind {
	case patchBase:
		width = 8
		v, err := mapOld(fp.base)
		if err != nil {
			return err
		}
		value = v
	case patchRelMoof:
		width = 4
		target, err := mapOld(int64(p.oldStart) + fp.rel)
		if err != nil {
			return err
		}
		value = target - int64(p.newStart)
	case patchRelBase:
		width = 4
		nb, err := mapOld(fp.base)
		if err != nil {
			return err
		}
		target, err := mapOld(fp.base + fp.rel)
		if err != nil {
			return err
		}
		value = target - nb
	}
	if fp.at < 0 || fp.at+width > len(p.bytes) {
		return fmt.Errorf("%w: internal error: offset outside its box", ErrMalformed)
	}
	if width == 4 {
		if value < -(1<<31) || value >= 1<<31 {
			return fmt.Errorf("%w: rewritten fragment offset does not fit 32 bits", ErrLimit)
		}
		binary.BigEndian.PutUint32(p.bytes[fp.at:], uint32(int32(value)))
		return nil
	}
	binary.BigEndian.PutUint64(p.bytes[fp.at:], uint64(value))
	return nil
}
