package clean

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// Canon CR2 files are TIFF files with a 16-byte CR2 header: "II*\0", the offset
// of IFD0, "CR", a version and the offset of the raw IFD. The cleaner changes the
// file in place, so every structure keeps its offset and its length, and the
// maker-note offsets (absolute) and the strip offsets stay valid.
//
// The design is claim-based. A structure that is kept (the header, each IFD table,
// each kept out-of-line value, each strip) is claimed as a live byte span. Every
// byte that no live span claims is zeroed and counted in a finding. Bytes after
// the last live span are cut off and counted as trailing. Two live spans that
// overlap are refused, because a kept structure must not share bytes with another.
//
// Kept maker-note entries are Canon's decoding data. The CameraSettings and
// ShotInfo entries keep only their length field: the proof (LibRaw, see
// scripts/gates/dng_libraw.py) decodes the same with the other fields zeroed.
// darktable was not checked. The ColorData entry is kept whole and not zeroed: it
// was not tested field by field, so no field is removed from it.

const (
	cr2TagMake       = 0x010f
	cr2TagModel      = 0x0110
	cr2TagDateTime   = 0x0132
	cr2TagStripOff   = 0x0111
	cr2TagStripCount = 0x0117
	cr2TagJPEGOff    = 0x0201
	cr2TagJPEGLen    = 0x0202
	cr2TagExif       = 0x8769
	cr2TagGPS        = 0x8825
	cr2TagMakerNote  = 0x927c
	cr2HeaderSize    = 16
	cr2MaxIFDs       = 8
)

// cr2ImageKeep are the image structure tags of the raw and preview IFDs. The CR2
// raw structure tags are 0xc5d8 and 0xc5e0 (raw data description), 0xc5d9 (raw
// kind), 0xc640 (lossless slice layout a decoder needs), 0xc6c5 and 0xc6dc.
var cr2ImageKeep = keySet([]uint16{
	0x0100, 0x0101, 0x0102, 0x0103, 0x0106, 0x0111, 0x0112, 0x0115, 0x0116,
	0x0117, 0x011a, 0x011b, 0x011c, 0x0128,
	0xc5d8, 0xc5d9, 0xc5e0, 0xc640, 0xc6c5, 0xc6dc,
})

// cr2MakerKeep are the Canon maker-note entries a decoder needs: CameraSettings,
// ShotInfo, CanonModelID (the model identity, kept like Make and Model; the 7D
// Mark II decodes differently without it), SensorInfo and ColorData. Serial
// number, owner, firmware, file and directory indices, and camera information are
// removed.
var cr2MakerKeep = keySet([]uint16{0x0001, 0x0004, 0x0010, 0x00e0, 0x4001})

// cr2ZeroTags are the kept maker-note entries whose short fields after the first
// (the length) are zeroed. Exposure, lens, self-timer and flash fields live there.
var cr2ZeroTags = keySet([]uint16{0x0001, 0x0004})

// cr2Entry is one IFD entry and the file position of its 12 bytes.
type cr2Entry struct {
	pos int
	tag uint16
	typ uint16
	cnt uint32
	val uint32
}

// cr2Span is a byte range of the file.
type cr2Span struct{ from, to int }

// cr2Cleaner holds the file being rewritten and the byte spans that are claimed.
type cr2Cleaner struct {
	j    *job
	out  []byte
	live []cr2Span
	seen map[int]bool
}

// cleanCR2 cleans a Canon CR2 file.
func cleanCR2(j *job, data []byte) ([]byte, error) {
	if len(data) < cr2HeaderSize || string(data[0:4]) != "II*\x00" || string(data[8:10]) != "CR" {
		return nil, fmt.Errorf("%w: CR2 header is truncated or wrong", ErrMalformed)
	}
	c := &cr2Cleaner{j: j, out: append([]byte(nil), data...), seen: map[int]bool{}}
	c.live = append(c.live, cr2Span{from: 0, to: cr2HeaderSize})
	off := int(binary.LittleEndian.Uint32(data[4:8]))
	first, _, err := c.entries(off)
	if err != nil {
		return nil, err
	}
	if maker := c.stringTag(first, cr2TagMake); len(maker) < 5 || maker[:5] != "Canon" {
		return nil, fmt.Errorf("%w: CR2 of maker %q is not checked; only Canon is cleaned", ErrUnsupported, maker)
	}
	idx := 0
	for off != 0 {
		if idx == cr2MaxIFDs {
			return nil, fmt.Errorf("%w: CR2 has more than %d IFDs", ErrLimit, cr2MaxIFDs)
		}
		if c.seen[off] {
			return nil, fmt.Errorf("%w: CR2 IFD chain returns to offset %d", ErrMalformed, off)
		}
		c.seen[off] = true
		if err := c.j.tick(); err != nil {
			return nil, err
		}
		next, err := c.ifd(off, idx)
		if err != nil {
			return nil, err
		}
		off = next
		idx++
	}
	return c.finish()
}

// u16 and u32 read little-endian values with bounds checks.
func (c *cr2Cleaner) u16(at int) (uint16, error) {
	if at < 0 || at+2 > len(c.out) {
		return 0, fmt.Errorf("%w: CR2 value at %d is outside the file", ErrMalformed, at)
	}
	return binary.LittleEndian.Uint16(c.out[at:]), nil
}

func (c *cr2Cleaner) u32(at int) (uint32, error) {
	if at < 0 || at+4 > len(c.out) {
		return 0, fmt.Errorf("%w: CR2 value at %d is outside the file", ErrMalformed, at)
	}
	return binary.LittleEndian.Uint32(c.out[at:]), nil
}

// entries reads the table of the IFD at off. It returns the entries and the
// offset of the next-IFD pointer.
func (c *cr2Cleaner) entries(off int) ([]cr2Entry, int, error) {
	n, err := c.u16(off)
	if err != nil {
		return nil, 0, err
	}
	end := off + 2 + 12*int(n)
	if end+4 > len(c.out) {
		return nil, 0, fmt.Errorf("%w: CR2 IFD at %d runs past the file", ErrMalformed, off)
	}
	ents := make([]cr2Entry, 0, n)
	for i := 0; i < int(n); i++ {
		p := off + 2 + 12*i
		tag, _ := c.u16(p)
		typ, _ := c.u16(p + 2)
		cnt, _ := c.u32(p + 4)
		val, _ := c.u32(p + 8)
		ents = append(ents, cr2Entry{pos: p, tag: tag, typ: typ, cnt: cnt, val: val})
	}
	return ents, end, nil
}

// cr2TypeSize returns the size of one value of a TIFF type (0 for unknown).
func cr2TypeSize(t uint16) int {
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
	return 0
}

// valueSpan returns the bytes an entry's value occupies when it is out of line
// (more than four bytes). It returns false for inline values.
func valueSpan(e cr2Entry) (cr2Span, bool) {
	size := uint64(cr2TypeSize(e.typ)) * uint64(e.cnt)
	if size <= 4 {
		return cr2Span{}, false
	}
	return cr2Span{from: int(e.val), to: int(uint64(e.val) + size)}, true
}

// claim records a live span. The span must lie inside the file.
func (c *cr2Cleaner) claim(s cr2Span, what string) error {
	if s.from < 0 || s.to > len(c.out) || s.from > s.to {
		return fmt.Errorf("%w: CR2 %s lies outside the file", ErrMalformed, what)
	}
	if s.from < s.to {
		c.live = append(c.live, s)
	}
	return nil
}

// claimEntry claims the out-of-line value of an entry, if it has one.
func (c *cr2Cleaner) claimEntry(e cr2Entry, what string) error {
	if s, ok := valueSpan(e); ok {
		return c.claim(s, fmt.Sprintf("%s value of tag %#x", what, e.tag))
	}
	return nil
}

// ifd cleans one IFD and returns the offset of the next one.
func (c *cr2Cleaner) ifd(off, idx int) (int, error) {
	ents, nextPos, err := c.entries(off)
	if err != nil {
		return 0, err
	}
	next, err := c.u32(nextPos)
	if err != nil {
		return 0, err
	}
	where := fmt.Sprintf("CR2 IFD %d", idx)
	maker := c.stringTag(ents, cr2TagMake)
	var keep []cr2Entry
	for _, e := range ents {
		switch {
		case e.tag == cr2TagMake || e.tag == cr2TagModel:
			if idx != 0 {
				c.drop(e, where+" make or model outside IFD0")
				continue
			}
			c.j.keep(KindDevice, where+" camera make or model, kept", 1)
			keep = append(keep, e)
		case e.tag == cr2TagDateTime:
			c.drop(e, where+" date")
		case e.tag == cr2TagExif && idx == 0:
			if err := c.exif(e, maker); err != nil {
				return 0, err
			}
			keep = append(keep, e)
		case e.tag == cr2TagGPS:
			c.j.remove(KindGPS, where+" GPS IFD pointer", 1)
		case e.tag == cr2TagStripOff, e.tag == cr2TagStripCount, e.tag == cr2TagJPEGOff, e.tag == cr2TagJPEGLen:
			keep = append(keep, e)
		case cr2ImageKeep[e.tag]:
			keep = append(keep, e)
		default:
			c.drop(e, fmt.Sprintf("%s tag %#x", where, e.tag))
		}
	}
	if err := c.images(ents, where); err != nil {
		return 0, err
	}
	vals := make(map[int]uint32, len(ents))
	for _, e := range ents {
		vals[e.pos] = e.val
	}
	for i := range keep {
		keep[i].val = vals[keep[i].pos] // strip and JPEG counts may have been rewritten
	}
	for _, e := range keep {
		if e.tag == cr2TagMakerNote {
			continue // the maker note claims its own kept entries
		}
		if err := c.claimEntry(e, where); err != nil {
			return 0, err
		}
	}
	if err := c.writeTable(off, nextPos, keep, next); err != nil {
		return 0, err
	}
	return int(next), nil
}

// stringTag returns the text of an ASCII entry, or "" when it is absent or out of range.
func (c *cr2Cleaner) stringTag(ents []cr2Entry, tag uint16) string {
	for _, e := range ents {
		if e.tag != tag {
			continue
		}
		s, ok := valueSpan(e)
		if !ok || s.from < 0 || s.to > len(c.out) {
			return ""
		}
		return string(c.out[s.from:s.to])
	}
	return ""
}

// drop reports a removed entry. Its value bytes are not claimed, so they are zeroed.
func (c *cr2Cleaner) drop(e cr2Entry, what string) {
	c.j.remove(cr2Kind(e.tag), what, 1)
}

// cr2Kind classifies a dropped tag for the report.
func cr2Kind(tag uint16) Kind {
	switch tag {
	case cr2TagDateTime:
		return KindDates
	case cr2TagGPS:
		return KindGPS
	}
	return KindUnknownBlock
}

// exif handles the Exif IFD. Only the maker-note entry is kept; the maker note is
// cleaned by its own rules.
func (c *cr2Cleaner) exif(e cr2Entry, maker string) error {
	ptr := int(e.val)
	ents, nextPos, err := c.entries(ptr)
	if err != nil {
		return err
	}
	var keep []cr2Entry
	for _, g := range ents {
		if g.tag == cr2TagMakerNote {
			if err := c.makerNote(g, maker); err != nil {
				return err
			}
			keep = append(keep, g)
			continue
		}
		c.drop(g, fmt.Sprintf("Exif tag %#x", g.tag))
	}
	return c.writeTable(ptr, nextPos, keep, 0)
}

// makerNote cleans a Canon maker note. Only Canon is cleaned here. The kept
// entries are claimed; the zeroed fields stay inside their claimed spans.
func (c *cr2Cleaner) makerNote(e cr2Entry, maker string) error {
	if len(maker) < 5 || maker[:5] != "Canon" {
		return fmt.Errorf("%w: CR2 maker note of %q is not checked", ErrUnsupported, maker)
	}
	mn := int(e.val)
	ents, nextPos, err := c.entries(mn)
	if err != nil {
		return err
	}
	var keep []cr2Entry
	for _, g := range ents {
		if cr2MakerKeep[g.tag] {
			if err := c.claimEntry(g, "Canon maker note"); err != nil {
				return err
			}
			if cr2ZeroTags[g.tag] && g.typ == 3 {
				if n := c.zeroShorts(g); n > 0 {
					c.j.remove(KindUserData, fmt.Sprintf("Canon maker note tag %#x: %d fields zeroed (exposure, ISO, lens, self-timer, flash, white balance mode; LibRaw decodes the same, darktable not checked)", g.tag, n), n)
				}
			}
			keep = append(keep, g)
			continue
		}
		c.drop(g, fmt.Sprintf("Canon maker note tag %#x", g.tag))
	}
	c.j.keep(KindUserData, fmt.Sprintf("Canon maker note: %d decoding entries kept", len(keep)), 1)
	return c.writeTable(mn, nextPos, keep, 0)
}

// zeroShorts zeroes the SHORT fields of a kept entry after the first (the length
// field) and returns how many it zeroed. The value is claimed, so the bytes are in
// the file.
func (c *cr2Cleaner) zeroShorts(e cr2Entry) int {
	s, ok := valueSpan(e)
	if !ok {
		return 0
	}
	n := 0
	for i := 2; i+2 <= s.to-s.from; i += 2 {
		binary.LittleEndian.PutUint16(c.out[s.from+i:], 0)
		n++
	}
	return n
}

// writeTable rewrites an IFD table with the kept entries and the next-IFD pointer,
// and claims the whole table. The old table tail is not claimed, so it is zeroed.
func (c *cr2Cleaner) writeTable(off, nextPos int, keep []cr2Entry, next uint32) error {
	binary.LittleEndian.PutUint16(c.out[off:], uint16(len(keep)))
	for i, e := range keep {
		p := off + 2 + 12*i
		binary.LittleEndian.PutUint16(c.out[p:], e.tag)
		binary.LittleEndian.PutUint16(c.out[p+2:], e.typ)
		binary.LittleEndian.PutUint32(c.out[p+4:], e.cnt)
		binary.LittleEndian.PutUint32(c.out[p+8:], e.val)
	}
	newNext := off + 2 + 12*len(keep)
	binary.LittleEndian.PutUint32(c.out[newNext:], next)
	return c.claim(cr2Span{from: off, to: newNext + 4}, "IFD table")
}

// images cleans the strips and the JPEG preview of an IFD, in place.
func (c *cr2Cleaner) images(ents []cr2Entry, where string) error {
	comp := uint32(1)
	for _, e := range ents {
		if e.tag == 0x0103 {
			comp = e.val & 0xffff
		}
	}
	for _, e := range ents {
		if e.tag != cr2TagStripOff && e.tag != cr2TagJPEGOff {
			continue
		}
		if e.cnt != 1 {
			return fmt.Errorf("%w: %s has %d strips; one is supported", ErrUnsupported, where, e.cnt)
		}
		if e.tag == cr2TagJPEGOff || comp == 6 {
			if err := c.jpegSpan(ents, e, where); err != nil {
				return err
			}
			continue
		}
		if comp != 1 {
			return fmt.Errorf("%w: %s compression %d is not checked", ErrUnsupported, where, comp)
		}
		// Uncompressed pixels carry no metadata; the bytes are claimed as they are.
		cnt, ok := stripCount(ents)
		if !ok {
			return fmt.Errorf("%w: %s strip has no byte count", ErrMalformed, where)
		}
		if err := c.claim(cr2Span{from: int(e.val), to: int(uint64(e.val) + uint64(cnt))}, where+" uncompressed strip"); err != nil {
			return err
		}
	}
	return nil
}

// stripCount returns the byte count of the strip in ents.
func stripCount(ents []cr2Entry) (uint32, bool) {
	for _, e := range ents {
		if e.tag == cr2TagStripCount {
			return e.val, true
		}
	}
	return 0, false
}

// jpegSpan cleans the JPEG at an offset entry. Its count entry is found in ents
// (strip byte count or JPEG length). A lossless raw JPEG is only checked: it must
// carry no APP or COM segment, because its data is not rewritten.
func (c *cr2Cleaner) jpegSpan(ents []cr2Entry, off cr2Entry, where string) error {
	var cntTag uint16 = cr2TagStripCount
	if off.tag == cr2TagJPEGOff {
		cntTag = cr2TagJPEGLen
	}
	// The table is searched again for each JPEG that its entries name.
	if err := c.j.reuse(int64(12 * len(ents))); err != nil {
		return err
	}
	var cnt *cr2Entry
	for i := range ents {
		if ents[i].tag == cntTag {
			cnt = &ents[i]
		}
	}
	if cnt == nil {
		return fmt.Errorf("%w: %s JPEG has no byte count", ErrMalformed, where)
	}
	from := int(off.val)
	size := int(cnt.val)
	if from < 0 || size < 4 || uint64(from)+uint64(size) > uint64(len(c.out)) {
		return fmt.Errorf("%w: %s JPEG runs past the file", ErrMalformed, where)
	}
	body := c.out[from : from+size]
	if body[0] != 0xFF || body[1] != 0xD8 {
		return fmt.Errorf("%w: %s JPEG does not start with a JPEG marker", ErrMalformed, where)
	}
	sof, err := cr2SOF(body)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrMalformed, where, err)
	}
	if sof == 0xC3 { // lossless: checked, not rewritten
		if err := cr2NoMetadataSegments(body); err != nil {
			return fmt.Errorf("%w: %s raw JPEG %v", ErrUnsupported, where, err)
		}
		return c.claim(cr2Span{from: from, to: from + size}, where+" raw JPEG")
	}
	cleaned, err := cleanJPEG(c.j, body)
	if err != nil {
		return err
	}
	if len(cleaned) > size {
		return fmt.Errorf("%w: %s cleaned JPEG is longer than the original", ErrMalformed, where)
	}
	copy(c.out[from:], cleaned)
	cnt.val = uint32(len(cleaned))
	binary.LittleEndian.PutUint32(c.out[cnt.pos+8:], cnt.val)
	return c.claim(cr2Span{from: from, to: from + len(cleaned)}, where+" JPEG")
}

// cr2SOF returns the frame marker of a JPEG (for example 0xC0 baseline, 0xC3
// lossless), after checking the segment structure.
func cr2SOF(b []byte) (byte, error) {
	pos := 2
	for pos+4 <= len(b) {
		if b[pos] != 0xFF {
			return 0, fmt.Errorf("JPEG segment marker missing")
		}
		m := b[pos+1]
		if m == 0xFF {
			pos++
			continue
		}
		if m == 0xDA || m == 0xD9 {
			return 0, fmt.Errorf("JPEG has no frame before its scan")
		}
		n := int(binary.BigEndian.Uint16(b[pos+2:]))
		if n < 2 || pos+2+n > len(b) {
			return 0, fmt.Errorf("JPEG segment runs past the data")
		}
		if m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC {
			return m, nil
		}
		pos += 2 + n
	}
	return 0, fmt.Errorf("JPEG has no frame header")
}

// cr2NoMetadataSegments checks that no APP or COM segment comes before the scan.
func cr2NoMetadataSegments(b []byte) error {
	pos := 2
	for pos+4 <= len(b) {
		m := b[pos+1]
		if m == 0xDA {
			return nil
		}
		if (m >= 0xE0 && m <= 0xEF) || m == 0xFE {
			return fmt.Errorf("has an APP or COM segment (marker %#x)", m)
		}
		n := int(binary.BigEndian.Uint16(b[pos+2:]))
		if n < 2 || pos+2+n > len(b) {
			return fmt.Errorf("has a segment that runs past the data")
		}
		pos += 2 + n
	}
	return nil
}

// finish checks the claimed spans and rewrites the file. The spans are sorted once
// (O(n log n) in the number of spans); overlapping spans are refused. Bytes that no
// span claims are zeroed and counted; bytes after the last span are cut off and
// counted as trailing data.
func (c *cr2Cleaner) finish() ([]byte, error) {
	return cr2Finish(c.j, c.out, c.live)
}

// cr2Finish is finish on explicit data, so the sweep can be tested alone.
func cr2Finish(j *job, out []byte, live []cr2Span) ([]byte, error) {
	spans := append([]cr2Span(nil), live...)
	sort.Slice(spans, func(a, b int) bool { return spans[a].from < spans[b].from })
	pos, unclaimed := 0, 0
	for _, s := range spans {
		if s.from < pos {
			return nil, fmt.Errorf("%w: CR2 structures overlap at byte %d", ErrMalformed, s.from)
		}
		if s.from > pos {
			unclaimed += zeroCount(out[pos:s.from])
			clear(out[pos:s.from])
		}
		pos = s.to
	}
	trailing := len(out) - pos
	// Only non-zero bytes are counted: a zero byte removes nothing, so a second
	// pass over a cleaned file reports nothing.
	if unclaimed > 0 {
		j.remove(KindUnknownBlock, "CR2 bytes no structure uses, zeroed", unclaimed)
	}
	if trailing > 0 {
		j.remove(KindTrailing, "CR2 bytes after the last structure", trailing)
	}
	return out[:pos], nil
}

// zeroCount returns the number of non-zero bytes in b.
func zeroCount(b []byte) int {
	n := 0
	for _, x := range b {
		if x != 0 {
			n++
		}
	}
	return n
}
