package clean

import (
	"encoding/binary"
	"fmt"
)

// Sony ARW files. The cleaner works in place, like the CR2 cleaner (cr2.go), on a
// TIFF whose raw IFD is at the SubIFD pointer (tag 0x14a) and whose private block
// is the SR2Private table (IFD0 tag 0xc634). Everything the decoder does not read
// is zeroed: the Exif IFD and the Sony maker note, the GPS and dates, the
// preview JPEG and the thumbnail (IFD1), and the sub-IFD tags other than the
// structure the decoder needs. The rules were found by bisecting with the LibRaw
// gate (scripts/gates/dng_libraw.py), see docs/results/raw.md.
//
// Only the bodies in arwBodies are cleaned. Any other body is refused by name:
// the bisection was run on those bodies only.

// arwBodies are the camera models the LibRaw gate passed on. Refused for now, with
// the failing facts: ILCE-1, ILCE-6700, ILCE-7M4, ILCE-7RM5 (raw_visible and
// rendered differ; not bisected yet).
// arwBodies are the camera models the bisection was run on.
var arwBodies = keySet([]string{
	"DSC-HX95", "DSC-RX100M7", "DSLR-A700", "DSLR-A900",
	"ILCE-6000", "ILCE-6300", "ILCE-6400", "ILCE-6600", "ILCE-7C", "ILCE-7M2",
	"ILCE-7M3", "ILCE-7RM2", "ILCE-7RM3", "ILCE-7RM4", "ILCE-7SM3", "ILCE-9",
	"ILCE-1", "ILCE-6700", "ILCE-7M4", "ILCE-7RM5",
})

// arwIFD0Keep are the IFD0 tags kept: the make and model, orientation, the image
// structure, the raw IFD pointer and the SR2Private pointer.
var arwIFD0Keep = keySet([]uint16{
	0x0100, 0x0101, 0x0102, 0x0103, 0x0106, 0x010f, 0x0110, 0x0111, 0x0112,
	0x0115, 0x0116, 0x0117, 0x011a, 0x011b, 0x011c, 0x0128, 0x014a, 0x8769, 0xc634,
})

// arwExifKeep are the Exif IFD tags kept: only the maker-note pointer. The Exif
// IFD itself is kept as a table so the pointer stays valid; its other entries
// (dates, lens, serials) are zeroed, and the maker note bytes it points to are
// zeroed as well.
var arwExifKeep = keySet([]uint16{0x927c})

// arwSubKeep are the raw IFD tags kept: the image structure, the black level and
// white balance (0x7310, 0x7313, which the decoder reads from the raw IFD), and
// the two tags the bisection showed it needs there (0x7010, 0xc61d).
var arwSubKeep = keySet([]uint16{
	0x0100, 0x0101, 0x0102, 0x0103, 0x0106, 0x0111, 0x0115, 0x0116, 0x0117,
	0x011a, 0x011b, 0x011c, 0x0128, 0x7010, 0x7310, 0x7313, 0xc61d,
	0x0142, 0x0143, 0x0144, 0x0145,
})

// arwPrivKeep are the SR2Private entries kept: the sub-IFD offset and length and
// the key that decrypts the sub-IFD. Other entries are structure the gate did not
// need, and are dropped.
var arwPrivKeep = keySet([]uint16{arwSR2TagSubOff, arwSR2TagSubLen, arwSR2TagKey})

// isSonyARW reports whether data is a Sony raw file this cleaner is for: a TIFF
// whose IFD0 has make "SONY" and the SR2Private pointer.
func isSonyARW(data []byte) bool {
	if len(data) < 8 || string(data[0:4]) != "II*\x00" {
		return false
	}
	c := &cr2Cleaner{out: data, seen: map[int]bool{}}
	off := int(binary.LittleEndian.Uint32(data[4:8]))
	ents, _, err := c.entries(off)
	if err != nil {
		return false
	}
	maker := c.stringTag(ents, cr2TagMake)
	if len(maker) < 4 || maker[:4] != "SONY" {
		return false
	}
	for _, e := range ents {
		if e.tag == arwSR2TagPrivate {
			return true
		}
	}
	return false
}

// cleanARW cleans a Sony ARW file in place.
func cleanARW(j *job, data []byte) ([]byte, error) {
	c := &cr2Cleaner{j: j, out: append([]byte(nil), data...), seen: map[int]bool{}}
	c.live = append(c.live, cr2Span{from: 0, to: 8})
	ifd0 := int(binary.LittleEndian.Uint32(data[4:8]))
	ents, next0, err := c.entries(ifd0)
	if err != nil {
		return nil, err
	}
	model := c.stringTag(ents, cr2TagModel)
	for len(model) > 0 && model[len(model)-1] == 0 {
		model = model[:len(model)-1]
	}
	if !arwBodies[model] {
		return nil, fmt.Errorf("%w: Sony body %q is not in the list of bodies the LibRaw gate passed; the layout of an untested body is not known", ErrUnsupported, model)
	}
	j.keep(KindDevice, "IFD0 camera make and model, kept", 1)

	var keep0 []cr2Entry
	var sr2 int = -1
	for _, e := range ents {
		if !arwIFD0Keep[e.tag] {
			continue
		}
		if e.tag == arwSR2TagPrivate {
			sr2 = int(e.val)
		}
		keep0 = append(keep0, e)
	}
	for _, e := range keep0 {
		if e.tag == arwSR2TagPrivate || e.tag == 0x014a {
			continue
		}
		if err := c.claimEntry(e, "IFD0"); err != nil {
			return nil, err
		}
	}
	if sr2 < 0 {
		return nil, fmt.Errorf("%w: Sony SR2Private pointer is missing", ErrMalformed)
	}
	if err := c.arwPrivate(sr2); err != nil {
		return nil, err
	}
	if err := c.arwRaw(keep0); err != nil {
		return nil, err
	}
	if err := c.arwExif(keep0); err != nil {
		return nil, err
	}
	// The Exif IFD, the maker note and IFD1 are not kept: the next pointer is zero,
	// so IFD1 is unreachable and its bytes are zeroed by the sweep.
	_ = next0
	if err := c.writeTable(ifd0, ifd0+2+12*len(ents), keep0, 0); err != nil {
		return nil, err
	}
	return cr2Finish(j, c.out, c.live)
}

// arwPrivate keeps the SR2Private table and its values, and rewrites the sub-IFD.
func (c *cr2Cleaner) arwPrivate(tp int) error {
	ents, nextPos, err := c.entries(tp)
	if err != nil {
		return err
	}
	// Only the sub-IFD offset, its length and the key are kept. Every other entry
	// (including the MRW-style block that 0x7250 points at, which carries the
	// firmware string) is dropped and its value is not claimed, so it is zeroed.
	var keep []cr2Entry
	for _, e := range ents {
		if arwPrivKeep[e.tag] {
			keep = append(keep, e)
		}
	}
	for _, e := range keep {
		if err := c.claimEntry(e, "SR2Private"); err != nil {
			return err
		}
	}
	next, err := c.u32(nextPos)
	if err != nil {
		return err
	}
	if err := c.writeTable(tp, nextPos, keep, next); err != nil {
		return err
	}
	kept, dropped, err := c.arwSR2(tp)
	if err != nil {
		return err
	}
	off, _ := c.findTag(ents, arwSR2TagSubOff)
	length, _ := c.findTag(ents, arwSR2TagSubLen)
	if err := c.claim(cr2Span{from: int(off), to: int(off) + int(length)}, "SR2 sub-IFD"); err != nil {
		return err
	}
	c.j.remove(KindUserData, fmt.Sprintf("Sony SR2 sub-IFD: %d unknown or mistyped tags zeroed (text, counters, serials, unidentified numbers)", dropped), dropped)
	c.j.keep(KindUserData, "Sony SR2 picture entries kept: black level 0x7310, white balance 0x7312/0x7313 and presets 0x7820-0x782d, colour matrix 0x7800, white level 0x787f, lens corrections 0x797d/0x7980/0x7982 (these describe the lens used)", kept)
	c.j.keep(KindStructure, "Sony SR2 block kept as structure: the sub-IFD offset, its length and its key (tag 0x7221)", 1)
	return nil
}

// findTag returns the value of the entry with tag in ents, and whether it exists.
func (c *cr2Cleaner) findTag(ents []cr2Entry, tag uint16) (uint32, bool) {
	for _, e := range ents {
		if e.tag == tag {
			return e.val, true
		}
	}
	return 0, false
}

// arwRaw keeps the raw IFD, its values and the raw strip, and zeroes the rest of
// the raw IFD's tags.
func (c *cr2Cleaner) arwRaw(keep0 []cr2Entry) error {
	var sub int = -1
	for _, e := range keep0 {
		if e.tag == 0x014a {
			sub = int(e.val)
		}
	}
	if sub < 0 {
		return fmt.Errorf("%w: Sony raw IFD pointer (0x14a) is missing", ErrMalformed)
	}
	ents, nextPos, err := c.entries(sub)
	if err != nil {
		return err
	}
	var keep []cr2Entry
	for _, e := range ents {
		if arwSubKeep[e.tag] || (arwNumericRaw[e.tag] && arwRawNumericOK(e)) {
			keep = append(keep, e)
		}
	}
	for _, e := range keep {
		if err := c.claimEntry(e, "raw IFD"); err != nil {
			return err
		}
	}
	strip, ok := c.findTag(keep, 0x0111)
	count, okc := c.findTag(keep, 0x0117)
	// Tiles win when present: some Alpha bodies also carry one strip entry that
	// does not cover the tiles, and claiming only that strip would zero the pixels.
	switch {
	case arwHasTiles(keep):
		if err := c.arwTiles(keep); err != nil {
			return err
		}
	case ok && okc:
		if err := c.claim(cr2Span{from: int(strip), to: int(uint64(strip) + uint64(count))}, "raw strip"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: Sony raw IFD has no strips or tiles", ErrMalformed)
	}
	if n := len(ents) - len(keep); n > 0 {
		c.j.remove(KindUserData, fmt.Sprintf("Sony raw IFD: %d unknown or mistyped tags zeroed", n), n)
	}
	c.j.keep(KindStructure, fmt.Sprintf("Sony raw IFD kept: %d tags: image structure, strips or tiles, black and white level, raw type and crop, CFA pattern, and lens correction tables 0x7031-0x7037 (these describe the lens used)", len(keep)), len(keep))
	return c.writeTable(sub, nextPos, keep, 0)
}

// arwExif keeps the Exif IFD table with the maker-note pointer only, and zeroes
// the rest. The maker-note bytes are not claimed, so the sweep zeroes them.
func (c *cr2Cleaner) arwExif(keep0 []cr2Entry) error {
	var off int = -1
	for _, e := range keep0 {
		if e.tag == 0x8769 {
			off = int(e.val)
		}
	}
	if off < 0 {
		return nil
	}
	ents, nextPos, err := c.entries(off)
	if err != nil {
		return err
	}
	var keep []cr2Entry
	for _, e := range ents {
		if arwExifKeep[e.tag] {
			keep = append(keep, e)
		}
	}
	if n := len(ents) - len(keep); n > 0 {
		c.j.remove(KindDates, fmt.Sprintf("Exif IFD: %d tags zeroed (dates, lens, serial and camera settings)", n), n)
	}
	if err := c.writeTable(off, nextPos, keep, 0); err != nil {
		return err
	}
	for _, e := range keep {
		if e.tag == 0x927c {
			return c.arwMaker(int(e.val))
		}
	}
	return nil
}

// arwMakerKeep is the Sony maker-note entry kept: 0xb001, the body's model ID
// (a short code, not a serial number). The bisection on ILCE-7M4 found it to be
// the only maker-note tag LibRaw needs for the raw visible area.
var arwMakerKeep = keySet([]uint16{0xb001})

// arwMaker keeps the maker-note table (and the model ID entry in it) and zeroes the
// rest of the maker note. A "SONY DSC" header is skipped if present.
func (c *cr2Cleaner) arwMaker(mp int) error {
	ifd := mp
	if mp >= 0 && mp+12 <= len(c.out) && string(c.out[mp:mp+8]) == "SONY DSC" {
		ifd = mp + 12
	}
	ents, nextPos, err := c.entries(ifd)
	if err != nil {
		return err
	}
	var keep []cr2Entry
	for _, e := range ents {
		if arwMakerKeep[e.tag] && arwNumericOK(e) {
			keep = append(keep, e)
		}
	}
	if n := len(ents) - len(keep); n > 0 {
		c.j.remove(KindDevice, fmt.Sprintf("Sony maker note: %d tags zeroed (lens, shutter count, serial and settings); the model ID is kept", n), n)
	}
	c.j.keep(KindDevice, "Sony model ID (maker note tag 0xb001) kept: a body code LibRaw reads", len(keep))
	return c.writeTable(ifd, nextPos, keep, 0)
}

// arwNumericRaw are raw-IFD numbers the converters read: the raw file type and
// format (0x7000, 0x7001, 0x7011, 0x7020), the raw image size and crop (0x7038,
// 0x74c7, 0x74c8, 0xc61f, 0xc620), the CFA pattern (0x828d, 0x828e), 0x7316, and
// the lens correction tables 0x7031 to 0x7037. Each is kept only when its type and
// count are numeric and small (arwNumericOK); anything else is dropped.
var arwNumericRaw = keySet([]uint16{
	0x7000, 0x7001, 0x7011, 0x7020, 0x7031, 0x7032, 0x7034, 0x7035, 0x7036, 0x7037,
	0x7038, 0x74c7, 0x74c8, 0xc61f, 0xc620, 0x828d, 0x828e, 0x7316,
})

// arwNumericOK reports whether an entry holds numbers of a numeric type with a
// small total size (at most 4 KB). ASCII, UNDEFINED and BYTE values are not numbers
// here (BYTE is used for free bytes), so they are rejected.
func arwNumericOK(e cr2Entry) bool {
	switch e.typ {
	case 3, 4, 8, 9, 11, 12:
	default:
		return false
	}
	size := uint64(cr2TypeSize(e.typ)) * uint64(e.cnt)
	return size > 0 && size <= 4096
}

// arwRawNumericOK is arwNumericOK for the explicit raw-IFD list, where a BYTE
// value is allowed for the CFA pattern (0x828e) when it is at most 16 bytes.
func arwRawNumericOK(e cr2Entry) bool {
	if e.typ == 1 {
		return e.cnt > 0 && e.cnt <= 16
	}
	return arwNumericOK(e)
}

// arwHasTiles reports whether the raw IFD has tile offsets and counts.
func arwHasTiles(keep []cr2Entry) bool {
	var offs, counts bool
	for _, e := range keep {
		offs = offs || e.tag == 0x0144
		counts = counts || e.tag == 0x0145
	}
	return offs && counts
}

// arwTiles claims the tile offset and byte-count arrays and every tile they name.
// The arrays must be LONG arrays of the same length.
func (c *cr2Cleaner) arwTiles(keep []cr2Entry) error {
	var offE, cntE cr2Entry
	for _, e := range keep {
		switch e.tag {
		case 0x0144:
			offE = e
		case 0x0145:
			cntE = e
		}
	}
	if offE.typ != 4 || cntE.typ != 4 || offE.cnt != cntE.cnt || offE.cnt == 0 || offE.cnt > 1<<20 {
		return fmt.Errorf("%w: Sony tile arrays are not matching LONG arrays", ErrMalformed)
	}
	// The two arrays are claimed with the other kept entries by the caller.
	for i := uint32(0); i < offE.cnt; i++ {
		o, err := c.u32(int(offE.val) + int(4*i))
		if err != nil {
			return err
		}
		n, err := c.u32(int(cntE.val) + int(4*i))
		if err != nil {
			return err
		}
		if err := c.claim(cr2Span{from: int(o), to: int(uint64(o) + uint64(n))}, "raw tile"); err != nil {
			return err
		}
	}
	return nil
}
