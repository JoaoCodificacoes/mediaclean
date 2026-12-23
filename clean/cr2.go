package clean

import (
	"encoding/binary"
	"fmt"
)

// Canon CR2 files are TIFF files with a 16-byte CR2 header: "II*\0", the offset
// of IFD0, "CR", a version and the offset of the raw IFD. The cleaner changes the
// file in place. Every structure keeps its offset and its length, so the
// maker-note offsets, which are absolute, stay valid. A dropped IFD entry is
// removed from its table, its value bytes are zeroed, and the table is shrunk.
// A JPEG preview is cleaned by the JPEG cleaner and its length is rewritten.
//
// Only the Canon maker-note entries that a decoder needs are kept (see
// cr2MakerKeep). The proof is scripts/gates/dng_libraw.py: LibRaw decodes the
// original and the cleaned file and compares the sensor values, levels, colour
// data, white balance and rendered output.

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
	cr2MaxIFDs       = 8
)

// cr2ImageKeep are the image structure tags of the raw and preview IFDs.
var cr2ImageKeep = keySet([]uint16{
	0x0100, 0x0101, 0x0102, 0x0103, 0x0106, 0x0111, 0x0112, 0x0115, 0x0116,
	0x0117, 0x011a, 0x011b, 0x011c, 0x0128,
	// CR2 raw structure: 0xc5d8 and 0xc5e0 describe the raw data, 0xc640 holds
	// the slice layout a decoder needs for the lossless raw strips.
	0xc5d8, 0xc5d9, 0xc5e0, 0xc640, 0xc6c5, 0xc6dc,
})

// cr2MakerKeep are the Canon maker-note entries a decoder needs: CameraSettings,
// ShotInfo, SensorInfo, ColorData and CanonModelID (the model identity, kept like
// Make and Model; the 7D Mark II decodes differently without it). Serial number,
// file and directory indices, firmware, owner and camera information are removed.
var cr2MakerKeep = keySet([]uint16{0x0001, 0x0004, 0x0010, 0x00e0, 0x4001})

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

// cr2Cleaner holds the file being rewritten and the ranges that stay in use
// (live) and the ranges that are dropped (dead). Dead ranges are zeroed at the
// end, after checking that none of them overlaps a live range.
type cr2Cleaner struct {
	j    *job
	out  []byte
	live []cr2Span
	dead []cr2Span
}

// cleanCR2 cleans a Canon CR2 file.
func cleanCR2(j *job, data []byte) ([]byte, error) {
	if len(data) < 16 || string(data[0:4]) != "II*\x00" || string(data[8:10]) != "CR" {
		return nil, fmt.Errorf("%w: CR2 header is truncated or wrong", ErrMalformed)
	}
	c := &cr2Cleaner{j: j, out: append([]byte(nil), data...)}
	off := int(binary.LittleEndian.Uint32(data[4:8]))
	first, _, err := c.entries(off)
	if err != nil {
		return nil, err
	}
	if maker := c.stringTag(first, cr2TagMake); len(maker) < 5 || maker[:5] != "Canon" {
		return nil, fmt.Errorf("%w: CR2 of maker %q is not checked; only Canon is cleaned", ErrUnsupported, maker)
	}
	var ifds []int
	for off != 0 {
		if len(ifds) == cr2MaxIFDs {
			return nil, fmt.Errorf("%w: CR2 has more than %d IFDs", ErrLimit, cr2MaxIFDs)
		}
		ifds = append(ifds, off)
		next, err := c.ifd(off, len(ifds)-1)
		if err != nil {
			return nil, err
		}
		off = next
	}
	if err := c.finish(); err != nil {
		return nil, err
	}
	return c.out, nil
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

// valueSpan returns the bytes an entry's value occupies when it is out of line.
// It returns false when the value is inline (four bytes or fewer).
func valueSpan(e cr2Entry) (cr2Span, bool) {
	size := uint64(cr2TypeSize(e.typ)) * uint64(e.cnt)
	if size <= 4 {
		return cr2Span{}, false
	}
	return cr2Span{from: int(e.val), to: int(e.val) + int(size)}, true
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
		if err := c.j.tick(); err != nil {
			return 0, err
		}
		switch {
		case e.tag == cr2TagMake || e.tag == cr2TagModel:
			if idx != 0 {
				c.drop(e, where+" make or model outside IFD0")
				continue
			}
			c.j.keep(KindDevice, where+" camera make or model, kept", 1)
			c.live = append(c.live, c.valueSpans(e)...)
			keep = append(keep, e)
		case e.tag == cr2TagDateTime:
			c.drop(e, where+" date")
		case e.tag == cr2TagExif && idx == 0:
			if err := c.exif(e, maker); err != nil {
				return 0, err
			}
			keep = append(keep, e)
		case e.tag == cr2TagGPS:
			c.dropGPS(e, where)
		case e.tag == cr2TagStripOff, e.tag == cr2TagStripCount:
			keep = append(keep, e)
		case e.tag == cr2TagJPEGOff || e.tag == cr2TagJPEGLen:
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
	for i := range keep {
		for _, e := range ents {
			if e.pos == keep[i].pos {
				keep[i].val = e.val // strip and JPEG counts may have been rewritten
			}
		}
	}
	c.write(off, nextPos, keep, next)
	return int(next), nil
}

// stringTag returns the text of an ASCII entry, or "" when it is absent.
func (c *cr2Cleaner) stringTag(ents []cr2Entry, tag uint16) string {
	for _, e := range ents {
		if e.tag != tag {
			continue
		}
		s, ok := valueSpan(e)
		if !ok {
			return ""
		}
		if s.to > len(c.out) {
			return ""
		}
		return string(c.out[s.from:s.to])
	}
	return ""
}

// valueSpans returns the live span of an out-of-line value, or nothing.
func (c *cr2Cleaner) valueSpans(e cr2Entry) []cr2Span {
	if s, ok := valueSpan(e); ok {
		return []cr2Span{s}
	}
	return nil
}

// drop removes an entry: its out-of-line value becomes dead bytes.
func (c *cr2Cleaner) drop(e cr2Entry, what string) {
	if s, ok := valueSpan(e); ok {
		c.dead = append(c.dead, s)
	}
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

// dropGPS removes the GPS pointer and the whole GPS table with its values.
func (c *cr2Cleaner) dropGPS(e cr2Entry, where string) {
	gps, err := c.u32(e.pos + 8)
	if err != nil {
		c.drop(e, where+" GPS pointer")
		return
	}
	ents, _, err := c.entries(int(gps))
	if err == nil {
		c.dead = append(c.dead, cr2Span{from: int(gps), to: int(gps) + 2 + 12*len(ents) + 4})
		for _, g := range ents {
			if s, ok := valueSpan(g); ok {
				c.dead = append(c.dead, s)
			}
		}
	}
	c.dead = append(c.dead, cr2Span{from: e.pos, to: e.pos + 12})
	c.j.remove(KindGPS, where+" GPS IFD", 1)
}

// exif handles the Exif IFD. Only the maker-note entry is kept; the maker note
// is cleaned by its own rules.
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
	c.write(ptr, nextPos, keep, 0)
	return nil
}

// makerNote cleans a Canon maker note. Other makers are refused: their
// maker-note formats are not checked here.
func (c *cr2Cleaner) makerNote(e cr2Entry, maker string) error {
	if len(maker) < 5 || maker[:5] != "Canon" {
		return fmt.Errorf("%w: CR2 maker note of %q is not checked", ErrUnsupported, maker)
	}
	mn := int(e.val)
	blobTo := mn + int(e.cnt)
	ents, nextPos, err := c.entries(mn)
	if err != nil {
		return err
	}
	var keep []cr2Entry
	for _, g := range ents {
		if cr2MakerKeep[g.tag] {
			c.live = append(c.live, c.valueSpans(g)...)
			keep = append(keep, g)
			continue
		}
		c.drop(g, fmt.Sprintf("Canon maker note tag %#x", g.tag))
	}
	c.j.keep(KindUserData, fmt.Sprintf("Canon maker note: %d decoding entries kept", len(keep)), 1)
	c.write(mn, nextPos, keep, 0)
	// Everything in the maker-note blob that no kept entry uses is dead: the
	// table (kept part), the kept values, and the gaps between them.
	tableEnd := mn + 2 + 12*len(keep) + 4
	c.live = append(c.live, cr2Span{from: mn, to: tableEnd})
	c.dead = append(c.dead, cr2ComplementSpans(mn, blobTo, c.live)...)
	return nil
}

// cr2ComplementSpans returns the parts of [from, to) that no span in live covers.
func cr2ComplementSpans(from, to int, live []cr2Span) []cr2Span {
	var out []cr2Span
	pos := from
	for pos < to {
		next := to
		covered := false
		for _, l := range live {
			if l.from <= pos && pos < l.to {
				pos = l.to
				covered = true
				break
			}
			if l.from > pos && l.from < next {
				next = l.from
			}
		}
		if !covered {
			out = append(out, cr2Span{from: pos, to: next})
			pos = next
		}
	}
	return out
}

// write rewrites an IFD table with the kept entries and the next-IFD pointer.
// The rest of the old table is zeroed. A zero next pointer leaves the IFD last.
func (c *cr2Cleaner) write(off, nextPos int, keep []cr2Entry, next uint32) {
	oldEnd := nextPos + 4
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
	if newNext+4 < oldEnd {
		c.dead = append(c.dead, cr2Span{from: newNext + 4, to: oldEnd})
	}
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
		switch e.tag {
		case cr2TagStripOff, cr2TagJPEGOff:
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
			// Uncompressed pixels carry no metadata; the bytes are kept as they are.
			c.live = append(c.live, cr2Span{from: int(e.val), to: int(e.val) + int(stripCount(ents))})
		}
	}
	return nil
}

// stripCount returns the byte count of the strip in ents.
func stripCount(ents []cr2Entry) uint32 {
	for _, e := range ents {
		if e.tag == cr2TagStripCount {
			return e.val
		}
	}
	return 0
}

// jpegSpan cleans the JPEG at an offset entry. Its count entry is found in ents
// (strip byte count or JPEG length). A lossless raw JPEG is only checked: it must
// carry no APP or COM segment, because its data is not rewritten.
func (c *cr2Cleaner) jpegSpan(ents []cr2Entry, off cr2Entry, where string) error {
	var cntTag uint16 = cr2TagStripCount
	if off.tag == cr2TagJPEGOff {
		cntTag = cr2TagJPEGLen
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
	if from < 0 || size < 4 || from+size > len(c.out) {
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
		c.live = append(c.live, cr2Span{from: from, to: from + size})
		return nil
	}
	cleaned, err := cleanJPEG(c.j, body)
	if err != nil {
		return err
	}
	if len(cleaned) > size {
		return fmt.Errorf("%w: %s cleaned JPEG is longer than the original", ErrMalformed, where)
	}
	copy(c.out[from:], cleaned)
	c.dead = append(c.dead, cr2Span{from: from + len(cleaned), to: from + size})
	c.live = append(c.live, cr2Span{from: from, to: from + len(cleaned)})
	cnt.val = uint32(len(cleaned))
	binary.LittleEndian.PutUint32(c.out[cnt.pos+8:], cnt.val)
	return nil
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

// finish checks that no dead range overlaps a live one, then zeroes the dead ranges.
func (c *cr2Cleaner) finish() error {
	for _, d := range c.dead {
		if d.from < 0 || d.to > len(c.out) || d.from > d.to {
			return fmt.Errorf("%w: CR2 dropped range is outside the file", ErrMalformed)
		}
		for _, l := range c.live {
			if d.from < l.to && l.from < d.to {
				return fmt.Errorf("%w: CR2 dropped data overlaps kept data at %d", ErrMalformed, d.from)
			}
		}
	}
	for _, d := range c.dead {
		clear(c.out[d.from:d.to])
	}
	return nil
}
