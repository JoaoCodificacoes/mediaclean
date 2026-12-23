package clean

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
)

// Canon CR3 raw files are ISO-BMFF boxes. The raw image tracks (CRAW) are
// copied byte for byte. Only the metadata around them is changed, in place, so
// no offset moves: a removed value is zeroed, a removed TIFF entry becomes a
// dead entry (tag 0xfffe), and a box keeps its size.
//
// What is kept is what LibRaw reads for the picture: the make and model, the
// exposure and lens tags, and the maker-note picture settings (camera settings,
// shot info, model ID, processing info and the sensor crop). The rest is
// zeroed. The rule set was chosen by the LibRaw gate (scripts/gates/dng_libraw.py)
// on seven Canon bodies: the Canon EOS M200, R10, R50 V, R100, R6 Mark III, 90D
// and 200D Mark II. An untested body is refused, not guessed at.

const (
	cr3UUIDCMT  = "85c0b687820f11e08111f4ce462b6a48" // Canon metadata uuid box (CMT1-4, THMB)
	cr3UUIDXMP  = "be7acfcb97a942e89c71999491e3afac" // XMP packet uuid box
	cr3UUIDPRVW = "eaf42b5e1c984b88b9fbb7dc406e4d16" // preview JPEG uuid box
	cr3MaxDepth = 6                                  // nesting bound for the box walk
	cr3DeadTag  = 0xfffe                             // a removed TIFF entry
)

// cr3EXIFKeep lists the CMT2 (Exif) tags kept: exposure, lens, image size and
// colour-space tags LibRaw and the picture need.
var cr3EXIFKeep = map[uint16]bool{
	0x829a: true, 0x829d: true, 0x8822: true, 0x8827: true, 0x8830: true,
	0x8832: true, 0x9201: true, 0x9202: true, 0x9204: true, 0x9207: true,
	0x9209: true, 0x920a: true, 0xa001: true, 0xa002: true, 0xa003: true,
	0xa405: true, 0xa20e: true, 0xa20f: true,
}

// cr3MakerKeep lists the CMT3 (Canon maker note) tags kept: CameraSettings
// (0x1), ShotInfo (0x4), CanonModelID (0x10), ProcessingInfo (0xa0) and
// SensorInfo (0xe0, the sensor size and crop).
var cr3MakerKeep = map[uint16]bool{0x0001: true, 0x0004: true, 0x0010: true, 0x00a0: true, 0x00e0: true}

// cr3CMT1Zero lists the CMT1 text tags whose values are zeroed: DateTime,
// Artist and Copyright.
var cr3CMT1Zero = map[uint16]Kind{0x0132: KindDates, 0x013b: KindAuthor, 0x8298: KindAuthor}

// cr3Box is one ISO-BMFF box: its offset, the offset of its body (after the
// header, and for a uuid box after the 16-byte usertype is not counted here),
// and its end.
type cr3Box struct {
	typ        string
	start      int
	body       int
	end        int
	uuid       string
	childStart int
}

// cr3Boxes lists the boxes in data[from:to]. Each size is checked against the
// range, and an integer overflow or a box past the end is refused.
func cr3Boxes(data []byte, from, to int) ([]cr3Box, error) {
	var out []cr3Box
	p := from
	for p < to {
		if to-p < 8 {
			return nil, fmt.Errorf("%w: CR3 box header is cut short at %d", ErrMalformed, p)
		}
		size := uint64(binary.BigEndian.Uint32(data[p:]))
		hdr := 8
		switch size {
		case 0:
			size = uint64(to - p)
		case 1:
			if to-p < 16 {
				return nil, fmt.Errorf("%w: CR3 large box header is cut short at %d", ErrMalformed, p)
			}
			size = binary.BigEndian.Uint64(data[p+8:])
			hdr = 16
		}
		if size < uint64(hdr) || size > uint64(to-p) {
			return nil, fmt.Errorf("%w: CR3 box at %d has size %d past its parent", ErrMalformed, p, size)
		}
		end := p + int(size)
		b := cr3Box{typ: string(data[p+4 : p+8]), start: p, body: p + hdr, end: end, childStart: p + hdr}
		if b.typ == "uuid" {
			if end-b.body < 16 {
				return nil, fmt.Errorf("%w: CR3 uuid box at %d has no usertype", ErrMalformed, p)
			}
			b.uuid = hex.EncodeToString(data[b.body : b.body+16])
			b.childStart = b.body + 16
		}
		out = append(out, b)
		p = end
	}
	return out, nil
}

// cr3Find returns the first box of the given type in a list.
func cr3Find(boxes []cr3Box, typ string) (cr3Box, bool) {
	for _, b := range boxes {
		if b.typ == typ {
			return b, true
		}
	}
	return cr3Box{}, false
}

// cr3Walk calls fn for every box at depth 0 and in the containers below it,
// bounded by cr3MaxDepth.
func cr3Walk(data []byte, from, to, depth int, fn func(cr3Box) error) error {
	if depth > cr3MaxDepth {
		return fmt.Errorf("%w: CR3 nesting deeper than %d", ErrLimit, cr3MaxDepth)
	}
	boxes, err := cr3Boxes(data, from, to)
	if err != nil {
		return err
	}
	for _, b := range boxes {
		if err := fn(b); err != nil {
			return err
		}
		switch b.typ {
		case "moov", "trak", "mdia", "minf", "stbl":
			if err := cr3Walk(data, b.childStart, b.end, depth+1, fn); err != nil {
				return err
			}
		case "uuid":
			if err := cr3Walk(data, b.childStart, b.end, depth+1, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

// cr3Track is the first sample of one track: where it starts and how long it
// is. Only a track with exactly one sample and one chunk is accepted.
type cr3Track struct {
	sampleFormat string
	off, size    int
}

// cr3Tracks reads the sample table of every trak in moov, in file order.
func cr3Tracks(data []byte, moov cr3Box) ([]cr3Track, error) {
	var out []cr3Track
	boxes, err := cr3Boxes(data, moov.childStart, moov.end)
	if err != nil {
		return nil, err
	}
	for _, tk := range boxes {
		if tk.typ != "trak" {
			continue
		}
		t, err := cr3TrackOne(data, tk)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// cr3TrackOne reads one track's stsd, stsz, and chunk offset tables.
func cr3TrackOne(data []byte, tk cr3Box) (cr3Track, error) {
	var t cr3Track
	st, err := cr3StblOf(data, tk)
	if err != nil {
		return t, err
	}
	stsd, ok1 := cr3Find(st, "stsd")
	stsz, ok2 := cr3Find(st, "stsz")
	co, ok3 := cr3Find(st, "co64")
	if !ok1 || !ok2 || !ok3 {
		return t, fmt.Errorf("%w: CR3 track has no stsd, stsz or co64 table", ErrUnsupported)
	}
	if stsd.end-stsd.body < 16 {
		return t, fmt.Errorf("%w: CR3 track sample description is cut short", ErrMalformed)
	}
	t.sampleFormat = string(data[stsd.body+12 : stsd.body+16])
	if stsz.end-stsz.body < 12 || co.end-co.body < 8 {
		return t, fmt.Errorf("%w: CR3 sample table is cut short", ErrMalformed)
	}
	sampleSize := binary.BigEndian.Uint32(data[stsz.body+4:])
	count := binary.BigEndian.Uint32(data[stsz.body+8:])
	chunks := binary.BigEndian.Uint32(data[co.body+4:])
	if count != 1 || chunks != 1 {
		return t, fmt.Errorf("%w: CR3 track has %d samples in %d chunks; only one sample and one chunk is a tested layout", ErrUnsupported, count, chunks)
	}
	if sampleSize == 0 {
		if stsz.end-stsz.body < 16 {
			return t, fmt.Errorf("%w: CR3 sample size is cut short", ErrMalformed)
		}
		sampleSize = binary.BigEndian.Uint32(data[stsz.body+12:])
	}
	if co.end-co.body < 16 {
		return t, fmt.Errorf("%w: CR3 chunk offset is cut short", ErrMalformed)
	}
	off := binary.BigEndian.Uint64(data[co.body+8:])
	if off > uint64(len(data)) || uint64(sampleSize) > uint64(len(data))-off {
		return t, fmt.Errorf("%w: CR3 sample at %d, %d bytes, is past the end of the file", ErrMalformed, off, sampleSize)
	}
	t.off = int(off)
	t.size = int(sampleSize)
	return t, nil
}

// cr3StblOf returns the children of a track's stbl box (trak > mdia > minf > stbl).
func cr3StblOf(data []byte, tk cr3Box) ([]cr3Box, error) {
	var stbl cr3Box
	var found bool
	err := cr3Walk(data, tk.childStart, tk.end, 0, func(b cr3Box) error {
		if b.typ == "stbl" && !found {
			stbl, found = b, true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: CR3 track has no sample table", ErrUnsupported)
	}
	return cr3Boxes(data, stbl.childStart, stbl.end)
}

// cleanCR3 cleans a Canon CR3 file in place: see the comment at the top of this file.
func cleanCR3(j *job, data []byte) ([]byte, error) {
	out := append([]byte(nil), data...)
	top, err := cr3Boxes(data, 0, len(data))
	if err != nil {
		return nil, err
	}
	moov, ok := cr3Find(top, "moov")
	if !ok {
		return nil, fmt.Errorf("%w: CR3 has no moov box", ErrUnsupported)
	}
	tracks, err := cr3Tracks(data, moov)
	if err != nil {
		return nil, err
	}
	if len(tracks) < 4 {
		return nil, fmt.Errorf("%w: CR3 has %d tracks; the tested layout has four", ErrUnsupported, len(tracks))
	}
	if err := cr3CheckSamples(data, top, moov, tracks); err != nil {
		return nil, err
	}
	if err := cr3MetaBoxes(j, out, data, moov); err != nil {
		return nil, err
	}
	if err := cr3XMP(j, out, top); err != nil {
		return nil, err
	}
	if err := cr3Previews(j, out, data, top, tracks[0]); err != nil {
		return nil, err
	}
	if err := cr3Dates(j, out, data, moov); err != nil {
		return nil, err
	}
	if err := cr3Timed(j, out, tracks[3]); err != nil {
		return nil, err
	}
	return out, nil
}

// cr3CheckSamples refuses a file in which a track sample overlaps a metadata
// region the cleaner changes: the XMP and preview boxes, the Canon uuid box, or
// the mvhd, tkhd and mdhd boxes. Such a sample would be changed, and a second
// pass would read the changed bytes.
func cr3CheckSamples(data []byte, top []cr3Box, moov cr3Box, tracks []cr3Track) error {
	var meta []cr3Span
	for _, b := range top {
		if b.typ == "uuid" && (b.uuid == cr3UUIDXMP || b.uuid == cr3UUIDPRVW) {
			meta = append(meta, cr3Span{b.childStart, b.end})
		}
	}
	err := cr3Walk(data, moov.childStart, moov.end, 0, func(b cr3Box) error {
		switch b.typ {
		case "uuid":
			if b.uuid == cr3UUIDCMT {
				meta = append(meta, cr3Span{b.childStart, b.end})
			}
		case "mvhd", "tkhd", "mdhd":
			meta = append(meta, cr3Span{b.body, b.end})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i, t := range tracks {
		if cr3Overlaps(meta, t.off, t.off+t.size) {
			return fmt.Errorf("%w: CR3 track %d sample overlaps a metadata box the cleaner changes", ErrMalformed, i)
		}
	}
	return nil
}

// cr3MetaBoxes cleans the Canon CMT and THMB blocks inside moov.
func cr3MetaBoxes(j *job, out, data []byte, moov cr3Box) error {
	kids, err := cr3Boxes(data, moov.childStart, moov.end)
	if err != nil {
		return err
	}
	for _, b := range kids {
		if b.typ != "uuid" {
			continue
		}
		switch b.uuid {
		case cr3UUIDCMT:
			if err := cr3CanonBlocks(j, out, data, b); err != nil {
				return err
			}
		}
	}
	return nil
}

// cr3CanonBlocks cleans the CMT1-4 TIFF blocks and the THMB thumbnail in the
// Canon uuid box.
func cr3CanonBlocks(j *job, out, data []byte, uuid cr3Box) error {
	blocks, err := cr3Boxes(data, uuid.childStart, uuid.end)
	if err != nil {
		return err
	}
	for _, b := range blocks {
		switch b.typ {
		case "THMB":
			zeroRange(out, b.body, b.end)
			j.remove(KindThumbnail, "CR3 THMB thumbnail", 1)
		case "CMT1":
			if err := cr3CMT1(j, out, data, b); err != nil {
				return err
			}
		case "CMT2":
			if err := cr3TIFFKeep(j, out, data, b, cr3EXIFKeep, "CR3 CMT2 Exif", KindStructure); err != nil {
				return err
			}
		case "CMT3":
			if err := cr3TIFFKeep(j, out, data, b, cr3MakerKeep, "CR3 CMT3 Canon maker note", KindStructure); err != nil {
				return err
			}
		case "CMT4":
			ents, err := cr3TIFFEntries(data, b)
			if err != nil {
				return err
			}
			zeroRange(out, b.body+8, b.end)
			j.remove(KindGPS, "CR3 CMT4 GPS block (payload zeroed, TIFF header kept)", len(ents))
		}
	}
	return nil
}

// cr3Ent is one TIFF IFD entry: its position in the block and its decoded fields.
type cr3Ent struct {
	pos   int // offset of the entry within the block body
	tag   uint16
	typ   uint16
	count uint32
	val   uint32
	size  int // total size of the value in bytes
}

// cr3TIFFEntries reads the IFD0 entries of a little-endian CMT block. A
// big-endian block is not in the tested layout and is refused.
func cr3TIFFEntries(data []byte, b cr3Box) ([]cr3Ent, error) {
	p := data[b.body:b.end]
	if len(p) < 8 {
		return nil, fmt.Errorf("%w: CR3 CMT block is cut short", ErrMalformed)
	}
	if string(p[:2]) != "II" {
		return nil, fmt.Errorf("%w: CR3 CMT block is not little-endian; that layout is not tested", ErrUnsupported)
	}
	if binary.LittleEndian.Uint16(p[2:]) != 42 {
		return nil, fmt.Errorf("%w: CR3 CMT block has no TIFF magic 42", ErrMalformed)
	}
	ifd := uint64(binary.LittleEndian.Uint32(p[4:]))
	if ifd < 8 || ifd+2 > uint64(len(p)) {
		return nil, fmt.Errorf("%w: CR3 CMT IFD offset is out of range", ErrMalformed)
	}
	n := uint64(binary.LittleEndian.Uint16(p[ifd:]))
	if ifd+2+12*n > uint64(len(p)) {
		return nil, fmt.Errorf("%w: CR3 CMT IFD runs past its block", ErrMalformed)
	}
	out := make([]cr3Ent, 0, n)
	for i := uint64(0); i < n; i++ {
		pos := int(ifd + 2 + 12*i)
		e := cr3Ent{
			pos:   pos,
			tag:   binary.LittleEndian.Uint16(p[pos:]),
			typ:   binary.LittleEndian.Uint16(p[pos+2:]),
			count: binary.LittleEndian.Uint32(p[pos+4:]),
			val:   binary.LittleEndian.Uint32(p[pos+8:]),
		}
		e.size = cr3TypeSize(e.typ) * int(e.count)
		if e.size > 4 && uint64(e.val)+uint64(e.size) > uint64(len(p)) {
			return nil, fmt.Errorf("%w: CR3 CMT value for tag %#x runs past its block", ErrMalformed, e.tag)
		}
		out = append(out, e)
	}
	return out, nil
}

// cr3TypeSize is the byte size of one value of a TIFF type. An unknown type is
// one byte, which keeps the check conservative.
func cr3TypeSize(t uint16) int {
	switch t {
	case 1, 2, 6, 7:
		return 1
	case 3, 8:
		return 2
	case 4, 9, 11:
		return 4
	case 5, 10, 12:
		return 8
	}
	return 1
}

// cr3Span is a byte range inside a TIFF block, relative to the block body.
type cr3Span struct{ from, to int }

// cr3Protected returns the ranges of a TIFF block that must never be zeroed: its
// header and its IFD0 table. A value that points into either is left as it is,
// so a second pass reads the same table.
func cr3Protected(ents []cr3Ent) []cr3Span {
	prot := []cr3Span{{0, 8}}
	if len(ents) > 0 {
		prot = append(prot, cr3Span{ents[0].pos - 2, ents[len(ents)-1].pos + 16})
	}
	return prot
}

// cr3Overlaps reports whether [from, to) meets any span in list.
func cr3Overlaps(list []cr3Span, from, to int) bool {
	for _, s := range list {
		if s.from < to && from < s.to {
			return true
		}
	}
	return false
}

// cr3CMT1 zeroes the text values of the CMT1 tags in cr3CMT1Zero, and counts
// what is kept.
func cr3CMT1(j *job, out, data []byte, b cr3Box) error {
	ents, err := cr3TIFFEntries(data, b)
	if err != nil {
		return err
	}
	p := b.body
	prot := cr3Protected(ents)
	zeroed := 0
	for _, e := range ents {
		kind, ok := cr3CMT1Zero[e.tag]
		if !ok || e.typ != 2 || e.count <= 4 {
			continue
		}
		if cr3Overlaps(prot, int(e.val), int(e.val)+int(e.count)) {
			continue
		}
		zeroRange(out, p+int(e.val), p+int(e.val)+int(e.count))
		j.remove(kind, fmt.Sprintf("CR3 CMT1 tag %#x text zeroed", e.tag), 1)
		zeroed++
	}
	j.keep(KindDevice, "CR3 CMT1 make, model, size and orientation tags kept", len(ents)-zeroed)
	return nil
}

// cr3TIFFKeep makes every CMT2 or CMT3 entry not on the keep list dead, and
// zeroes its out-of-line value unless a kept value overlaps it. It counts the
// kept and removed entries exactly.
func cr3TIFFKeep(j *job, out, data []byte, b cr3Box, keep map[uint16]bool, what string, kind Kind) error {
	ents, err := cr3TIFFEntries(data, b)
	if err != nil {
		return err
	}
	p := b.body
	spans := cr3Protected(ents)
	kept := 0
	for _, e := range ents {
		if keep[e.tag] {
			kept++
			if e.size > 4 {
				spans = append(spans, cr3Span{int(e.val), int(e.val) + e.size})
			}
		}
	}
	removed := 0
	for _, e := range ents {
		if keep[e.tag] {
			continue
		}
		removed++
		if e.size > 4 {
			from, to := int(e.val), int(e.val)+e.size
			if !cr3Overlaps(spans, from, to) {
				zeroRange(out, p+from, p+to)
			}
		}
		binary.LittleEndian.PutUint16(out[p+e.pos:], cr3DeadTag)
	}
	if removed > 0 {
		j.remove(kind, fmt.Sprintf("%s tags not on the keep list zeroed", what), removed)
	}
	j.keep(kind, fmt.Sprintf("%s tags kept (exposure, lens, size or maker-note picture settings)", what), kept)
	return nil
}

// cr3XMP zeroes the XMP packet of the top-level XMP uuid box, keeping its
// usertype and size.
func cr3XMP(j *job, out []byte, top []cr3Box) error {
	for _, b := range top {
		if b.typ == "uuid" && b.uuid == cr3UUIDXMP {
			zeroRange(out, b.childStart, b.end)
			j.remove(KindXMP, "CR3 XMP packet zeroed", 1)
		}
	}
	return nil
}

// cr3Previews cleans the embedded preview JPEG in the PRVW uuid box and the
// JPEG of the first track.
func cr3Previews(j *job, out, data []byte, top []cr3Box, first cr3Track) error {
	for _, b := range top {
		if b.typ != "uuid" || b.uuid != cr3UUIDPRVW {
			continue
		}
		i := indexJPEG(data[b.body:b.end])
		if i >= 0 {
			if err := cr3JPEGClean(j, out, data, b.body+i, b.end, "CR3 PRVW preview JPEG"); err != nil {
				return err
			}
		}
	}
	if len(data) >= first.off+2 && string(data[first.off:first.off+2]) == "\xff\xd8" {
		return cr3JPEGClean(j, out, data, first.off, first.off+first.size, "CR3 JPEG track")
	}
	return fmt.Errorf("%w: CR3 first track is not a JPEG preview; that layout is not tested", ErrUnsupported)
}

// indexJPEG returns the offset of the first JPEG start marker, or -1.
func indexJPEG(b []byte) int {
	for i := 0; i+3 <= len(b); i++ {
		if b[i] == 0xff && b[i+1] == 0xd8 && b[i+2] == 0xff {
			return i
		}
	}
	return -1
}

// cr3JPEGClean zeroes the payload of every APPn segment except APP0 (JFIF),
// APP2 (ICC) and APP14 (Adobe), and of every COM segment. Segment headers stay,
// so the sizes do not change.
func cr3JPEGClean(j *job, out, data []byte, start, end int, what string) error {
	if end > len(data) || start+2 > end || data[start] != 0xff || data[start+1] != 0xd8 {
		return fmt.Errorf("%w: %s is not a JPEG", ErrMalformed, what)
	}
	zeroed, kept := 0, 0
	p := start + 2
	for p+4 <= end {
		if data[p] != 0xff {
			break
		}
		m := data[p+1]
		if m == 0xd9 || m == 0xda {
			break
		}
		if m == 0x01 || (m >= 0xd0 && m <= 0xd8) {
			p += 2
			continue
		}
		ln := int(binary.BigEndian.Uint16(data[p+2:]))
		if ln < 2 || p+2+ln > end {
			break
		}
		if (m >= 0xe1 && m <= 0xef && m != 0xe0 && m != 0xe2 && m != 0xee) || m == 0xfe {
			zeroRange(out, p+4, p+2+ln)
			zeroed++
		} else if m >= 0xe0 && m <= 0xef {
			kept++
		}
		p += 2 + ln
	}
	if zeroed > 0 {
		j.remove(KindDevice, what+" metadata segments zeroed (EXIF, XMP, comments and other APPn)", zeroed)
	}
	if kept > 0 {
		j.keep(KindColorProfile, what+" JFIF, ICC and Adobe segments kept", kept)
	}
	return nil
}

// cr3Dates zeroes the creation and modification times of mvhd, tkhd and mdhd.
func cr3Dates(j *job, out, data []byte, moov cr3Box) error {
	n := 0
	err := cr3Walk(data, moov.childStart, moov.end, 0, func(b cr3Box) error {
		if b.typ != "mvhd" && b.typ != "tkhd" && b.typ != "mdhd" {
			return nil
		}
		if b.end-b.body < 4 {
			return fmt.Errorf("%w: CR3 %s is cut short", ErrMalformed, b.typ)
		}
		width := 8
		if data[b.body] == 1 {
			width = 16
		}
		if b.end-b.body < 4+width {
			return fmt.Errorf("%w: CR3 %s is cut short", ErrMalformed, b.typ)
		}
		zeroRange(out, b.body+4, b.body+4+width)
		n++
		return nil
	})
	if err != nil {
		return err
	}
	if n > 0 {
		j.remove(KindDates, "CR3 mvhd, tkhd and mdhd creation and modification times zeroed", n)
	}
	return nil
}

// cr3CTMDKeep lists the CTMD record types kept: the three colour and picture
// records (0x01010007-9) that the LibRaw gate reads for the white balance. The
// small timing and exposure records (types 1, 3, 4, 5) are zeroed: the gate
// passes without them.
var cr3CTMDKeep = map[uint32]bool{0x01010007: true, 0x01010008: true, 0x01010009: true}

// cr3Timed zeroes the payload of every CTMD record in the fourth track's sample
// whose type is not on cr3CTMDKeep.
func cr3Timed(j *job, out []byte, t cr3Track) error {
	if t.sampleFormat != "CTMD" {
		return fmt.Errorf("%w: CR3 fourth track is %q, not CTMD; that layout is not tested", ErrUnsupported, t.sampleFormat)
	}
	end := t.off + t.size
	p := t.off
	zeroed, kept := 0, 0
	for p+8 <= end {
		rs := int(binary.LittleEndian.Uint32(out[p:]))
		rt := binary.LittleEndian.Uint32(out[p+4:])
		if rs < 8 || p+rs > end {
			break
		}
		if cr3CTMDKeep[rt] {
			kept++
		} else {
			zeroRange(out, p+8, p+rs)
			zeroed++
		}
		p += rs
	}
	if zeroed > 0 {
		j.remove(KindUnknownBlock, "CR3 CTMD timed-metadata records zeroed (types other than the colour records 0x01010007-9)", zeroed)
	}
	if kept > 0 {
		j.keep(KindStructure, "CR3 CTMD colour and picture records kept (types 0x01010007-9, read for the white balance)", kept)
	}
	return nil
}

// zeroRange zeroes out[from:to]. The caller has checked the range against the file.
func zeroRange(out []byte, from, to int) {
	clear(out[from:to])
}
