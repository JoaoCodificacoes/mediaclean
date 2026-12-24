package clean

import (
	"encoding/binary"
	"fmt"
)

// Fixed CR3 boxes. The seven tested bodies carry the same bytes in these boxes,
// so the cleaner writes the shared bytes over them instead of trusting what the
// file holds. Where a value does vary (track width and height, the CTBO offsets)
// it is checked, and a file with a value outside the check is refused.

var cr3FTYP = []byte{
	0x63, 0x72, 0x78, 0x20, 0x00, 0x00, 0x00, 0x01, 0x63, 0x72, 0x78, 0x20,
	0x69, 0x73, 0x6f, 0x6d,
}

var cr3VMHD = []byte{
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
}

var cr3DREF = []byte{
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x0c,
	0x75, 0x72, 0x6c, 0x20, 0x00, 0x00, 0x00, 0x01,
}

var cr3CCTP = []byte{
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x03,
	0x00, 0x00, 0x00, 0x18, 0x43, 0x43, 0x44, 0x54, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01,
	0x00, 0x00, 0x00, 0x18, 0x43, 0x43, 0x44, 0x54, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02,
	0x00, 0x00, 0x00, 0x18, 0x43, 0x43, 0x44, 0x54, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x03,
}

var cr3MVHD = []byte{
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00,
	0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x40, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x05,
}

var cr3TKHD = []byte{
	0x00, 0x00, 0x00, 0x07, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x40, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
}

// fixedRange writes want over out[from:to], claims the range and counts one removal
// when any byte changed.
func (s *cr3State) fixedRange(from, to int, want []byte, kind Kind, label string) error {
	if to-from != len(want) {
		return fmt.Errorf("%w: CR3 fixed range is %d bytes; the tested layout has %d (%s)", ErrMalformed, to-from, len(want), label)
	}
	if err := s.claim(from, to); err != nil {
		return err
	}
	changed := false
	for i, v := range want {
		if s.data[from+i] != v {
			changed = true
		}
		s.out[from+i] = v
	}
	if changed {
		s.j.remove(kind, label, 1)
	}
	return nil
}

// fixedBox replaces the whole body of a box with the tested bytes.
func (s *cr3State) fixedBox(b cr3Box, want []byte, kind Kind, label string) error {
	if err := s.claim(b.start, b.body); err != nil {
		return err
	}
	return s.fixedRange(b.body, b.end, want, kind, label)
}

// mvhd keeps version 0 and replaces the rest with the tested values, dates included (they are zero in the template).
func (s *cr3State) mvhd(b cr3Box) error {
	if b.end-b.body < 1 || s.data[b.body] != 0 {
		return fmt.Errorf("%w: CR3 mvhd is not version 0", ErrMalformed)
	}
	return s.fixedBox(b, cr3MVHD, KindDates, "CR3 mvhd fields set to the tested values")
}

// tkhd checks the track id against the track's position and the width and height
// integer parts against the largest tested size, then writes the tested bytes.
func (s *cr3State) tkhd(b cr3Box, index int) error {
	if b.end-b.body != len(cr3TKHD) || s.data[b.body] != 0 {
		return fmt.Errorf("%w: CR3 tkhd is not the tested version 0 layout", ErrMalformed)
	}
	if id := binary.BigEndian.Uint32(s.data[b.body+12:]); id != uint32(index+1) {
		return fmt.Errorf("%w: CR3 track %d has id %d; the tested layout has %d", ErrMalformed, index, id, index+1)
	}
	for _, at := range []int{76, 80} {
		if binary.BigEndian.Uint32(s.data[b.body+at:])>>16 > cr3MaxSize {
			return fmt.Errorf("%w: CR3 tkhd size is above %d pixels", ErrMalformed, cr3MaxSize)
		}
	}
	want := append([]byte(nil), cr3TKHD...)
	binary.BigEndian.PutUint32(want[12:], uint32(index+1))
	copy(want[76:84], s.data[b.body+76:b.body+84])
	return s.fixedBox(b, want, KindDates, "CR3 tkhd fields set to the tested values")
}

// cr3MaxSize is the largest width or height (in pixels) the cleaner accepts in a track header.
const cr3MaxSize = 16384

// hdlr keeps the handler type (vide, soun or meta) and zeroes the rest of the fixed part.
func (s *cr3State) hdlr(b cr3Box) error {
	if b.end-b.body < 24 {
		return fmt.Errorf("%w: CR3 hdlr is cut short", ErrMalformed)
	}
	handler := string(s.data[b.body+8 : b.body+12])
	if handler != "vide" && handler != "soun" && handler != "meta" {
		return fmt.Errorf("%w: CR3 handler %q is not tested", ErrMalformed, handler)
	}
	want := make([]byte, 24)
	copy(want[8:12], handler)
	if err := s.claim(b.start, b.body); err != nil {
		return err
	}
	return s.fixedRange(b.body, b.body+24, want, KindSoftware, "CR3 hdlr fixed fields set to the tested values")
}

// ctbo checks the offset table: five entries, index equal to position, and every
// offset and size inside the file.
func (s *cr3State) ctbo(b cr3Box) error {
	if b.end-b.body != 4+20*5 || binary.BigEndian.Uint32(s.data[b.body:]) != 5 {
		return fmt.Errorf("%w: CR3 CTBO is not the five-entry layout", ErrMalformed)
	}
	for i := 0; i < 5; i++ {
		at := b.body + 4 + 20*i
		if binary.BigEndian.Uint32(s.data[at:]) != uint32(i+1) {
			return fmt.Errorf("%w: CR3 CTBO entry %d has the wrong index", ErrMalformed, i)
		}
		off := binary.BigEndian.Uint64(s.data[at+4:])
		size := binary.BigEndian.Uint64(s.data[at+12:])
		if off > uint64(len(s.data)) || size > uint64(len(s.data))-off {
			return fmt.Errorf("%w: CR3 CTBO entry %d points outside the file", ErrMalformed, i)
		}
	}
	return s.claim(b.start, b.end)
}

// dinf walks the data information box. Its data reference is a tested fixed value; any other child is zeroed and listed.
func (s *cr3State) dinf(b cr3Box) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, b.childStart, b.end)
	if err != nil {
		return err
	}
	for _, c := range kids {
		if c.typ == "dref" {
			if err := s.fixedBox(c, cr3DREF, KindStructure, "CR3 dref data reference set to the tested value"); err != nil {
				return err
			}
			continue
		}
		if err := s.claim(c.start, c.body); err != nil {
			return err
		}
		if err := s.zeroListed(c.body, c.end, KindUnknownBlock, "CR3 dinf child "+c.typ+" payload zeroed"); err != nil {
			return err
		}
	}
	return nil
}

// cr3CRAWHeader is the visual sample entry header the tested CRAW tracks share.
// Bytes 0-4 (size) and 32-36 (width, height) differ per track and are checked on their own.
var cr3CRAWHeader = []byte{
	0x00, 0x00, 0x00, 0x00, 0x43, 0x52, 0x41, 0x57, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x48, 0x00, 0x00, 0x00, 0x48, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x18,
	0xff, 0xff,
}

// craw checks one CRAW sample entry. The visual header must match the tested
// header outside the size and the width and height (checked to be at most
// cr3MaxSize). The four-byte gap must be one of the two tested values. CDI1 (with
// the IAD1 box inside it) and the other children are zeroed and listed; CMP1 is checked and kept.
func (s *cr3State) craw(e cr3Box) error {
	if e.end-e.start < 90 {
		return fmt.Errorf("%w: CR3 CRAW sample entry is cut short", ErrMalformed)
	}
	h := s.data[e.start : e.start+86]
	for k := range cr3CRAWHeader {
		if k < 4 || (k >= 32 && k < 36) {
			continue
		}
		if h[k] != cr3CRAWHeader[k] {
			return fmt.Errorf("%w: CR3 CRAW sample entry header differs from the tested layout at byte %d", ErrMalformed, k)
		}
	}
	for _, at := range []int{32, 34} {
		if binary.BigEndian.Uint16(s.data[e.start+at:]) > cr3MaxSize {
			return fmt.Errorf("%w: CR3 CRAW sample size is above %d pixels", ErrMalformed, cr3MaxSize)
		}
	}
	gap := string(s.data[e.start+86 : e.start+90])
	if gap != "\x00\x03\x00\x00" && gap != "\x00\x01\x00\x01" {
		return fmt.Errorf("%w: CR3 CRAW sample entry gap is not a tested value", ErrMalformed)
	}
	if err := s.claim(e.start, e.start+90); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, e.start+90, e.end)
	if err != nil {
		return err
	}
	for _, c := range kids {
		if c.typ == "CMP1" {
			if err := s.cmp1(c); err != nil {
				return err
			}
			continue
		}
		if err := s.claim(c.start, c.body); err != nil {
			return err
		}
		if err := s.zeroListed(c.body, c.end, KindUnknownBlock, "CR3 CRAW sample child "+c.typ+" payload zeroed"); err != nil {
			return err
		}
	}
	return nil
}

// cr3CMP1 is the CMP1 body of the tested raw tracks. Bytes 10-23 (four 16-bit
// sizes) and bytes 25, 26, 27, 30 and 31 vary per body; cmp1 checks them.
var cr3CMP1 = []byte{
	0xff, 0x00, 0x00, 0x30, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x06, 0x58,
	0x00, 0x00, 0x04, 0x38, 0x00, 0x00, 0x06, 0x58, 0x00, 0x00, 0x04, 0x38,
	0x0e, 0x40, 0x00, 0x00, 0x00, 0x00, 0x00, 0x70, 0x00, 0x00, 0x00, 0x00,
	0x01, 0x01, 0x00, 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x01, 0x00, 0x00,
	0x01, 0x01, 0x00, 0x00,
}

// cr3CMP1Dims are the byte offsets of the four 16-bit sizes in CMP1.
var cr3CMP1Dims = []int{10, 14, 18, 22}

// cr3CMP1Values lists the values seen at the bytes that vary in an enum-like way.
var cr3CMP1Values = map[int][]byte{
	25: {0x40, 0x41},
	26: {0x00, 0x03},
	27: {0x00, 0x80},
	30: {0x00, 0x02, 0x04},
	31: {0x20, 0x38, 0x70, 0xd8},
}

// cmp1 checks a CMP1 body against the tested layout: every byte outside the sizes and
// enum-like bytes must equal the tested value, the sizes must be at most cr3MaxSize,
// and the enum-like bytes must be a value seen in the tested bodies. The box is kept.
func (s *cr3State) cmp1(c cr3Box) error {
	if c.end-c.body != len(cr3CMP1) {
		return fmt.Errorf("%w: CR3 CMP1 is not the tested %d-byte layout", ErrMalformed, len(cr3CMP1))
	}
	body := s.data[c.body:c.end]
	masked := map[int]bool{}
	for _, at := range cr3CMP1Dims {
		masked[at], masked[at+1] = true, true
		if binary.BigEndian.Uint16(body[at:]) > cr3MaxSize {
			return fmt.Errorf("%w: CR3 CMP1 size is above %d pixels", ErrMalformed, cr3MaxSize)
		}
	}
	for at, vals := range cr3CMP1Values {
		masked[at] = true
		ok := false
		for _, v := range vals {
			if body[at] == v {
				ok = true
			}
		}
		if !ok {
			return fmt.Errorf("%w: CR3 CMP1 byte %d is not a tested value", ErrMalformed, at)
		}
	}
	for k := range body {
		if !masked[k] && body[k] != cr3CMP1[k] {
			return fmt.Errorf("%w: CR3 CMP1 byte %d differs from the tested layout", ErrMalformed, k)
		}
	}
	return s.claim(c.start, c.end)
}

// cr3CameraSettingsZero are the CameraSettings (tag 0x1) elements zeroed: SelfTimer
// (2), RecordMode (9) and EasyMode (11) are named by exiftool; the others are not
// named in its table. Element 0 is the array length and is never zeroed.
var cr3CameraSettingsZero = []int{2, 6, 8, 9, 11, 21, 30, 31, 36, 37, 38, 43, 44, 45}

// cr3ShotInfoZero are the ShotInfo (tag 0x4) elements zeroed: SequenceNumber (9),
// CameraTemperature (12), FlashGuideNumber (13), ControlMode (18) and AutoRotate (27)
// are named by exiftool; the others are not named in its table.
var cr3ShotInfoZero = []int{9, 11, 12, 13, 18, 22, 25, 27, 30, 31, 32}

// zeroMakerElements zeroes the listed elements of the CameraSettings and ShotInfo
// arrays in the Canon maker note IFD0 (CMT3). Each element that holds a non-zero
// value is listed. The LibRaw gate decides which elements may go.
func (s *cr3State) zeroMakerElements(c cr3Box) error {
	ents, _, err := cr3ReadIFD(s.data, c.body, c.end)
	if err != nil {
		return err
	}
	for _, e := range ents {
		var list []int
		var name string
		switch e.tag {
		case 0x0001:
			list, name = cr3CameraSettingsZero, "CameraSettings"
		case 0x0004:
			list, name = cr3ShotInfoZero, "ShotInfo"
		default:
			continue
		}
		if e.typ != 3 {
			continue
		}
		base := c.body + int(e.val)
		for _, idx := range list {
			if uint32(idx) >= e.count {
				continue
			}
			off := base + 2*idx
			if off < c.body || off+2 > c.end {
				return fmt.Errorf("%w: CR3 maker note %s element %d is outside its block", ErrMalformed, name, idx)
			}
			if s.data[off] == 0 && s.data[off+1] == 0 {
				continue
			}
			clear(s.out[off : off+2])
			s.j.remove(KindStructure, fmt.Sprintf("CR3 CMT3 %s element %d zeroed", name, idx), 1)
		}
	}
	return nil
}
