package clean

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// Fujifilm RAF is a fixed header, an embedded JPEG, a CFA header of records and a
// CFA data block that is a little-endian TIFF with its raw strips. The cleaner keeps
// the file layout and zeroes in place: offsets stay valid, and every byte that no
// decision claims is zeroed and counted. The rules were chosen by LibRaw gate runs
// on the tested bodies (see docs/results/raw.md), not by reading the format alone.

const rafMagic = "FUJIFILMCCD-RAW "

// rafTestedBodies are the camera strings of the bodies the LibRaw gate passed.
var rafTestedBodies = map[string]bool{"X-T3": true, "X-H1": true, "X-S10": true, "X-E2": true, "X-A2": true}

// rafTestedDirVersions are the directory versions seen on the tested bodies.
var rafTestedDirVersions = map[string]bool{"0100": true, "0101": true, "0300": true}

// rafTestedCompression are the compression flags (header offset 108) of the tested
// samples: 0 uncompressed, 2 lossless compressed, 3 compressed.
var rafTestedCompression = map[uint32]bool{0: true, 2: true, 3: true}

// rafCFAKeep are the CFA header records kept, with the length they must have.
// Records 0x0130 (CFA layout) and 0x0131 (colour pattern) are needed by LibRaw.
var rafCFAKeep = map[uint16]uint32{0x0130: 4, 0x0131: 36}

// rafFujiLayout are the entries of the Fuji IFD in the CFA data that LibRaw needs,
// with the type and count each has on that body. The layout is per body: X-A2 and
// X-E2 share one, X-H1, X-T3 and X-S10 share another. Entries not listed (0xf010 and
// above, and 0xf013 and 0xf014 on X-S10) are zeroed. A listed entry with another
// type or count refuses the file. Counts come from the tested samples.
var rafFujiLayout = map[string]map[uint16][2]uint32{
	"X-A2":  rafFujiTable(4, 23, 31),
	"X-E2":  rafFujiTable(36, 23, 31),
	"X-H1":  rafFujiTable(36, 19, 29),
	"X-T3":  rafFujiTable(36, 19, 29),
	"X-S10": rafFujiTable(36, 19, 29),
}

// rafFujiTable builds one body's table. The arguments are the counts of 0xf00a
// (type 4), 0xf00b (type 10) and 0xf00f (type 10); the other entries are fixed.
func rafFujiTable(f00a, f00b, f00f uint32) map[uint16][2]uint32 {
	t := map[uint16][2]uint32{0xf00a: {4, f00a}, 0xf00b: {10, f00b}, 0xf00c: {4, 8}, 0xf00d: {4, 3}, 0xf00e: {4, 3}, 0xf00f: {10, f00f}}
	for tag := uint16(0xf001); tag <= 0xf009; tag++ {
		t[tag] = [2]uint32{4, 1}
	}
	return t
}

// rafExifKeep: Exif values kept. ASCII values are zeroed except Make and Model (the
// tested camera names); the maker note and the user comment are zeroed. Numeric
// values and the IFD pointers are kept, because LibRaw reads the embedded JPEG's Exif.
func rafExifKeep(tag, typ uint16) (bool, error) {
	switch {
	case tag == 0x8769 || tag == 0xa005:
		return true, nil
	case tag == 0x927c || tag == 0x9286:
		return false, nil
	case typ == 2:
		return tag == 0x010f || tag == 0x0110, nil
	}
	return true, nil
}

// rafFujiKeepFn decides the entries of the CFA data IFD for one body.
func rafFujiKeepFn(layout map[uint16][2]uint32, tag, typ uint16, count uint32) (bool, error) {
	if tag == 0xf000 {
		return true, nil
	}
	want, ok := layout[tag]
	if !ok {
		return false, nil
	}
	if uint32(typ) != want[0] || count != want[1] {
		return false, fmt.Errorf("%w: RAF CFA tag %#x has type %d count %d; the tested layout has type %d count %d", ErrMalformed, tag, typ, count, want[0], want[1])
	}
	return true, nil
}

// zeroIfSet zeroes [from, to) and lists it when a byte is set, and claims it otherwise.
func (s *cr3State) zeroIfSet(from, to int, kind Kind, label string) error {
	for i := from; i < to; i++ {
		if s.data[i] != 0 {
			return s.zeroListed(from, to, kind, label)
		}
	}
	return s.claim(from, to)
}

// rafIFD walks one little-endian IFD at base+ifd inside [from, to). Every entry is
// claimed. A kept value is claimed; a dropped value is zeroed and listed. The IFD
// pointers of the Exif and interop IFDs, and the Fuji pointer in the CFA data, are
// followed. keep returns whether a value is kept, or an error for a bad entry.
func (s *cr3State) rafIFD(base, ifd, from, to int, what string, keep func(tag, typ uint16, count uint32) (bool, error), depth int, seen map[int]bool) error {
	if depth > 3 || ifd < 8 || base+ifd+2 > to {
		return fmt.Errorf("%w: RAF %s IFD is out of range", ErrMalformed, what)
	}
	pos := base + ifd
	if seen[pos] {
		return fmt.Errorf("%w: RAF %s IFD loops", ErrMalformed, what)
	}
	seen[pos] = true
	n := int(binary.LittleEndian.Uint16(s.data[pos:]))
	end := pos + 2 + 12*n + 4
	if end > to {
		return fmt.Errorf("%w: RAF %s IFD runs past its block", ErrMalformed, what)
	}
	if err := s.claim(pos, end); err != nil {
		return err
	}
	for i := 0; i < n; i++ {
		p := pos + 2 + 12*i
		tag := binary.LittleEndian.Uint16(s.data[p:])
		typ := binary.LittleEndian.Uint16(s.data[p+2:])
		count := binary.LittleEndian.Uint32(s.data[p+4:])
		size := uint64(cr3TypeSize(typ)) * uint64(count)
		var vs, ve int
		if size <= 4 {
			vs, ve = p+8, p+12
		} else {
			off := uint64(binary.LittleEndian.Uint32(s.data[p+8:]))
			if uint64(base)+off+size > uint64(to) {
				return fmt.Errorf("%w: RAF %s value for tag %#x runs past its block", ErrMalformed, what, tag)
			}
			vs = base + int(off)
			ve = vs + int(size)
		}
		if err := s.claim(p, p+12); err != nil {
			return err
		}
		ok, err := keep(tag, typ, count)
		if err != nil {
			return err
		}
		if (tag == 0x8769 || tag == 0xa005 || tag == 0xf000) && (typ == 4 || typ == 13) && count == 1 {
			if err := s.rafIFD(base, int(binary.LittleEndian.Uint32(s.data[p+8:])), from, to, what, keep, depth+1, seen); err != nil {
				return err
			}
		}
		if ok {
			if err := s.claim(vs, ve); err != nil {
				return err
			}
			continue
		}
		if ve > vs {
			if err := s.zeroListed(vs, ve, KindDevice, fmt.Sprintf("RAF %s tag %#x value zeroed", what, tag)); err != nil {
				return err
			}
		}
	}
	return s.claim(end-4, end)
}

// rafExif cleans the Exif block of the embedded JPEG: the TIFF at [start, end).
// The camera model must be the one in the header.
func (s *cr3State) rafExif(start, end int, model string) error {
	if end-start < 8 || string(s.data[start:start+2]) != "II" || binary.LittleEndian.Uint16(s.data[start+2:]) != 42 {
		return fmt.Errorf("%w: RAF Exif block is not a little-endian TIFF", ErrUnsupported)
	}
	if got := rafIFD0String(s.data, start, 0x0110); got != model {
		return fmt.Errorf("%w: RAF Exif model %q does not match the header %q", ErrMalformed, got, model)
	}
	if err := s.claim(start, start+8); err != nil {
		return err
	}
	ifd0 := int(binary.LittleEndian.Uint32(s.data[start+4:]))
	keep := func(tag, typ uint16, _ uint32) (bool, error) { return rafExifKeep(tag, typ) }
	if err := s.rafIFD(start, ifd0, start, end, "Exif", keep, 0, map[int]bool{}); err != nil {
		return err
	}
	next, err := s.rafNextIFD(start, ifd0, end)
	if err != nil || next == 0 {
		return err
	}
	// IFD1 describes the Exif thumbnail: a JPEG that is cleaned by the JPEG rules.
	if err := s.rafIFD(start, next, start, end, "Exif thumbnail", keep, 0, map[int]bool{}); err != nil {
		return err
	}
	after, err := s.rafNextIFD(start, next, end)
	if err != nil {
		return err
	}
	if after != 0 {
		return fmt.Errorf("%w: RAF Exif has a third IFD", ErrMalformed)
	}
	off, okOff := rafInlineLong(s.data, start, next, 0x0201)
	n, okLen := rafInlineLong(s.data, start, next, 0x0202)
	if !okOff || !okLen {
		return nil
	}
	from, to := start+off, start+off+n
	if to > end || to < from {
		return fmt.Errorf("%w: RAF Exif thumbnail runs past its block", ErrMalformed)
	}
	return s.cleanJPEG(from, to, "RAF Exif thumbnail")
}

// rafNextIFD returns the next-IFD pointer that follows the IFD at base+ifd.
func (s *cr3State) rafNextIFD(base, ifd, end int) (int, error) {
	pos := base + ifd
	if pos+2 > end {
		return 0, fmt.Errorf("%w: RAF Exif IFD is out of range", ErrMalformed)
	}
	n := int(binary.LittleEndian.Uint16(s.data[pos:]))
	at := pos + 2 + 12*n
	if at+4 > end {
		return 0, fmt.Errorf("%w: RAF Exif IFD runs past its block", ErrMalformed)
	}
	return int(binary.LittleEndian.Uint32(s.data[at:])), nil
}

// rafInlineLong reads a LONG entry with count 1 from the IFD at base+ifd.
func rafInlineLong(data []byte, base, ifd int, tag uint16) (int, bool) {
	pos := base + ifd
	n := int(binary.LittleEndian.Uint16(data[pos:]))
	for i := 0; i < n; i++ {
		p := pos + 2 + 12*i
		if binary.LittleEndian.Uint16(data[p:]) != tag {
			continue
		}
		if binary.LittleEndian.Uint16(data[p+2:]) != 4 || binary.LittleEndian.Uint32(data[p+4:]) != 1 {
			return 0, false
		}
		return int(binary.LittleEndian.Uint32(data[p+8:])), true
	}
	return 0, false
}

// rafAPP1 cleans one APP1 segment [start, end) of the embedded JPEG. An Exif block
// is cleaned by rafExif; any other APP1 (XMP and so on) is zeroed and listed.
func (s *cr3State) rafAPP1(start, end int, model string) error {
	const exifHead = "Exif\x00\x00"
	if end-start < 4+len(exifHead) || string(s.data[start+4:start+4+len(exifHead)]) != exifHead {
		return s.zeroListed(start+4, end, KindDevice, "RAF embedded JPEG APP1 payload zeroed")
	}
	if err := s.claim(start, start+4+len(exifHead)); err != nil {
		return err
	}
	return s.rafExif(start+4+len(exifHead), end, model)
}

// rafIFD0String reads an ASCII entry of IFD0 in a little-endian TIFF, without checks.
func rafIFD0String(data []byte, base int, tag uint16) string {
	ifd := base + int(binary.LittleEndian.Uint32(data[base+4:]))
	n := int(binary.LittleEndian.Uint16(data[ifd:]))
	for i := 0; i < n; i++ {
		p := ifd + 2 + 12*i
		if binary.LittleEndian.Uint16(data[p:]) != tag {
			continue
		}
		count := int(binary.LittleEndian.Uint32(data[p+4:]))
		off := base + int(binary.LittleEndian.Uint32(data[p+8:]))
		if count <= 4 {
			off = p + 8
		}
		if off < 0 || off+count > len(data) {
			return ""
		}
		return strings.TrimRight(string(data[off:off+count]), "\x00")
	}
	return ""
}

// cleanRAF cleans a Fujifilm RAF file. See the comment at the top of this file.
func cleanRAF(j *job, data []byte) ([]byte, error) {
	if len(data) < 148 || string(data[:16]) != rafMagic {
		return nil, fmt.Errorf("%w: file does not start with the RAF magic", ErrUnsupported)
	}
	if string(data[16:20]) != "0201" {
		return nil, fmt.Errorf("%w: RAF format version %q is not tested", ErrUnsupported, data[16:20])
	}
	model := strings.TrimRight(string(data[28:60]), "\x00")
	if !rafTestedBodies[model] {
		return nil, fmt.Errorf("%w: RAF body %q is not in the list the LibRaw gate passed", ErrUnsupported, model)
	}
	if !rafTestedDirVersions[string(data[60:64])] {
		return nil, fmt.Errorf("%w: RAF directory version %q is not tested", ErrUnsupported, data[60:64])
	}
	be := func(at int) uint32 { return binary.BigEndian.Uint32(data[at:]) }
	jo, jl, ho, hl, do, dl := int(be(84)), int(be(88)), int(be(92)), int(be(96)), int(be(100)), int(be(104))
	if !rafTestedCompression[be(108)] {
		return nil, fmt.Errorf("%w: RAF compression %d is not tested", ErrUnsupported, be(108))
	}
	if be(112) != be(104) {
		return nil, fmt.Errorf("%w: RAF CFA data length is repeated with another value", ErrMalformed)
	}
	regions := [][2]int{{0, 116}, {jo, jo + jl}, {ho, ho + hl}, {do, do + dl}}
	for _, r := range regions {
		if r[0] < 0 || r[1] < r[0] || r[1] > len(data) {
			return nil, fmt.Errorf("%w: RAF block %d-%d is outside the file", ErrMalformed, r[0], r[1])
		}
	}
	if jo < 116 {
		return nil, fmt.Errorf("%w: RAF embedded JPEG overlaps the header", ErrMalformed)
	}
	for i := range regions {
		for k := range regions {
			if i != k && regions[i][0] < regions[k][1] && regions[k][0] < regions[i][1] {
				return nil, fmt.Errorf("%w: RAF blocks overlap", ErrMalformed)
			}
		}
	}
	s := &cr3State{j: j, data: data, out: append([]byte(nil), data...)}
	s.app1 = func(start, end int) error { return s.rafAPP1(start, end, model) }
	if err := s.claim(0, 64); err != nil {
		return nil, err
	}
	if err := s.zeroIfSet(64, 84, KindStructure, "RAF header bytes 64-84 zeroed"); err != nil {
		return nil, err
	}
	if err := s.claim(84, 116); err != nil {
		return nil, err
	}
	if err := s.cleanJPEG(jo, jo+jl, "RAF embedded JPEG"); err != nil {
		return nil, err
	}
	if err := s.cfaHeader(ho, hl, model); err != nil {
		return nil, err
	}
	if err := s.cfaData(do, dl, model); err != nil {
		return nil, err
	}
	s.account()
	if err := s.sameTIFFHeaders(); err != nil {
		return nil, err
	}
	return s.out, nil
}

// cfaHeader walks the CFA header records. The records in rafCFAKeep are kept at the
// length they must have; every other record's value is zeroed and listed.
func (s *cr3State) cfaHeader(ho, hl int, model string) error {
	n := int(binary.BigEndian.Uint32(s.data[ho:]))
	if err := s.claim(ho, ho+4); err != nil {
		return err
	}
	p := ho + 4
	for i := 0; i < n; i++ {
		if p+4 > ho+hl {
			return fmt.Errorf("%w: RAF CFA header record %d is cut short", ErrMalformed, i)
		}
		tag := binary.BigEndian.Uint16(s.data[p:])
		l := int(binary.BigEndian.Uint16(s.data[p+2:]))
		if p+4+l > ho+hl {
			return fmt.Errorf("%w: RAF CFA header record %#x runs past the header", ErrMalformed, tag)
		}
		if tag == 0xc000 {
			if err := s.claim(p, p+4); err != nil {
				return err
			}
			if string(s.data[p+8:p+12]) == "WRTS" {
				if err := s.cfaWRTS(p+4, l); err != nil {
					return err
				}
			} else if err := s.cfaDims(p+4, l, model); err != nil {
				return err
			}
			p += 4 + l
			continue
		}
		if want, ok := rafCFAKeep[tag]; ok {
			if uint32(l) != want {
				return fmt.Errorf("%w: RAF CFA record %#x has length %d; the tested layout has %d", ErrMalformed, tag, l, want)
			}
			if err := s.claim(p, p+4+l); err != nil {
				return err
			}
		} else {
			if err := s.claim(p, p+4); err != nil {
				return err
			}
			if err := s.zeroListed(p+4, p+4+l, KindDevice, fmt.Sprintf("RAF CFA header record %#x zeroed", tag)); err != nil {
				return err
			}
		}
		p += 4 + l
	}
	if p != ho+hl {
		return fmt.Errorf("%w: RAF CFA header records do not fill the header length", ErrMalformed)
	}
	return nil
}

// cfaWRTS cleans the c000 record [d, d+l). The record holds a 4-byte count, then a
// "WRTS" block: its tag, a little-endian length, and a payload whose first
// little-endian u32 is the visible width (found by bisecting the X-H1 sample: the
// width is the only byte LibRaw needs from the payload). The tag, length and that
// u32 are kept; the count and the rest of the record are zeroed. The block length
// must fit in the record.
func (s *cr3State) cfaWRTS(d, l int) error {
	const keep = 16
	if l < keep || string(s.data[d+4:d+8]) != "WRTS" {
		return fmt.Errorf("%w: RAF CFA record 0xc000 has no WRTS block", ErrMalformed)
	}
	size := int(binary.LittleEndian.Uint32(s.data[d+8:]))
	if size < 0 || 4+size > l {
		return fmt.Errorf("%w: RAF CFA WRTS block runs past its record", ErrMalformed)
	}
	if err := s.zeroListed(d, d+4, KindDevice, "RAF CFA record 0xc000 count zeroed"); err != nil {
		return err
	}
	if err := s.claim(d+4, d+keep); err != nil {
		return err
	}
	return s.zeroListed(d+keep, d+l, KindDevice, "RAF CFA record 0xc000 WRTS payload zeroed")
}

// cfaDims cleans the c000 record [d, d+l) of the X-A2 and X-E2 layout, which has no
// WRTS block. Found by bisecting the samples: the record holds little-endian fields,
// and the visible height and width are the u16 at offset 4 and the u16 at offset 8
// (with the u16 at offset 2, which LibRaw also needs). The rest is zeroed and listed.
// Only these two bodies have this layout; any other body with it is refused.
func (s *cr3State) cfaDims(d, l int, model string) error {
	if model != "X-A2" && model != "X-E2" {
		return fmt.Errorf("%w: RAF CFA record 0xc000 has no WRTS block and body %q is not tested with that layout", ErrMalformed, model)
	}
	if l < 10 {
		return fmt.Errorf("%w: RAF CFA record 0xc000 is too short", ErrMalformed)
	}
	if err := s.zeroListed(d, d+2, KindDevice, "RAF CFA record 0xc000 leading fields zeroed"); err != nil {
		return err
	}
	if err := s.claim(d+2, d+6); err != nil {
		return err
	}
	if err := s.zeroListed(d+6, d+8, KindDevice, "RAF CFA record 0xc000 fields zeroed"); err != nil {
		return err
	}
	if err := s.claim(d+8, d+10); err != nil {
		return err
	}
	return s.zeroListed(d+10, d+l, KindDevice, "RAF CFA record 0xc000 fields zeroed")
}

// cfaData cleans the CFA data block: its little-endian TIFF entries decide the Fuji
// IFD, and the raw strips are claimed whole.
func (s *cr3State) cfaData(do, dl int, model string) error {
	layout, ok := rafFujiLayout[model]
	if !ok {
		return fmt.Errorf("%w: RAF body %q has no CFA layout", ErrUnsupported, model)
	}
	if dl < 8 || string(s.data[do:do+2]) != "II" || binary.LittleEndian.Uint16(s.data[do+2:]) != 42 {
		return fmt.Errorf("%w: RAF CFA data is not a little-endian TIFF", ErrUnsupported)
	}
	if err := s.rafIFD(do, 8, do, do+dl, "CFA", func(tag, typ uint16, count uint32) (bool, error) {
		return rafFujiKeepFn(layout, tag, typ, count)
	}, 0, map[int]bool{}); err != nil {
		return err
	}
	return s.claim(do, do+dl)
}
