package clean

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// Canon CR3 is an ISO-BMFF file. This cleaner works on an allow list and a byte
// account. Every box, table entry and JPEG segment is decided: kept (its bytes
// are claimed as structure or picture data), zeroed and listed, or dropped.
// Every byte that no decision claims (gaps, unreferenced IFDs, bytes after the
// last record) is zeroed and counted. Nothing moves, so the file keeps its size.
//
// The raw image tracks (CRAW) are claimed whole and never changed. The rules were
// checked by the LibRaw gate (scripts/gates/dng_libraw.py) on seven Canon bodies:
// the EOS M200, R10, R6 Mark III, R50 V, R100, 90D and 200D II. Any other body
// is refused: its layout has not been tested.

const (
	cr3UUIDCMT  = "85c0b687820f11e08111f4ce462b6a48" // Canon metadata uuid box (CNCV, CMT1-4, THMB, CTBO, CCTP)
	cr3UUIDXMP  = "be7acfcb97a942e89c71999491e3afac" // XMP packet uuid box
	cr3UUIDPRVW = "eaf42b5e1c984b88b9fbb7dc406e4d16" // preview JPEG uuid box
	cr3MaxDepth = 6                                  // nesting bound for the box walk
)

// cr3TestedModels are the camera model strings (CMT1 tag 0x110) of the bodies the
// gate passed. A file of any other model is refused.
var cr3TestedModels = map[string]bool{
	"Canon EOS M200": true, "Canon EOS R10": true, "Canon EOS R6 Mark III": true,
	"Canon EOS R50 V": true, "Canon EOS R100": true, "Canon EOS 90D": true,
	"Canon EOS 200D II": true,
}

// cr3Allow is one allowed TIFF entry: its type, and its count (0 is any count).
type cr3Allow struct {
	typ   uint16
	count uint32
}

// cr3CMT1Allow: the make, model, size, orientation and resolution tags of IFD0.
// DateTime, Artist and Copyright are not listed, so they are dropped.
var cr3CMT1Allow = map[uint16]cr3Allow{
	0x0100: {3, 1}, 0x0101: {3, 1}, 0x0102: {3, 3}, 0x0103: {3, 1},
	0x010f: {2, 0}, 0x0110: {2, 0}, 0x0112: {3, 1}, 0x011a: {5, 1},
	0x011b: {5, 1}, 0x0128: {3, 1},
}

// cr3CMT2Allow: the Exif tags kept: exposure, aperture, ISO, focal length, flash,
// lens and image size. Dates, user comments, versions and maker-note pointers are
// dropped.
var cr3CMT2Allow = map[uint16]cr3Allow{
	0x829a: {5, 1}, 0x829d: {5, 1}, 0x8822: {3, 1}, 0x8827: {3, 1},
	0x8830: {3, 1}, 0x8832: {4, 1}, 0x9201: {10, 1}, 0x9202: {5, 1},
	0x9204: {10, 1}, 0x9207: {3, 1}, 0x9209: {3, 1}, 0x920a: {5, 1},
	0xa001: {3, 1}, 0xa002: {3, 1}, 0xa003: {3, 1}, 0xa405: {3, 1},
	0xa20e: {5, 1}, 0xa20f: {5, 1},
}

// cr3MakerAllow: the Canon maker-note tags kept: camera settings, shot info,
// model ID, processing info and sensor size and crop. The gate needs these.
var cr3MakerAllow = map[uint16]cr3Allow{
	0x0001: {3, 0}, 0x0004: {3, 0}, 0x0010: {4, 1}, 0x00a0: {3, 0}, 0x00e0: {3, 0},
}

// cr3ColourAllow: the colour-data tags of the CTMD colour records (types
// 0x01010007-9). The gate needs these for the white balance and colour matrix.
var cr3ColourAllow = map[uint16]cr3Allow{
	0xa406: {3, 1}, 0x4001: {3, 0}, 0x4005: {7, 0}, 0x000d: {7, 0},
	0x4015: {7, 0}, 0x4033: {7, 0}, 0x402e: {7, 0},
}

// cr3ColourTypes are the CTMD record types that carry colour data.
var cr3ColourTypes = map[uint32]bool{0x01010007: true, 0x01010008: true, 0x01010009: true}

// cr3Span is a byte range [from, to) of the file.
type cr3Span struct{ from, to int }

// cr3Track is one track's single sample.
type cr3Track struct {
	format    string
	off, size int
}

// cr3State holds the output being built and the claims made so far.
type cr3State struct {
	j      *job
	data   []byte
	out    []byte
	claims []cr3Span
	tracks []cr3Track
	trackN int
}

func (s *cr3State) claim(from, to int) error {
	if from < 0 || to < from || to > len(s.data) {
		return fmt.Errorf("%w: CR3 range %d-%d is outside the file", ErrMalformed, from, to)
	}
	s.claims = append(s.claims, cr3Span{from, to})
	return nil
}

// zeroListed zeroes [from, to), claims it and lists it as one removed item.
func (s *cr3State) zeroListed(from, to int, kind Kind, label string) error {
	if err := s.claim(from, to); err != nil {
		return err
	}
	if to > from {
		clear(s.out[from:to])
		s.j.remove(kind, label, 1)
	}
	return nil
}

// cr3Boxes parses a range into boxes, strictly: every size must fit its parent.
type cr3Box struct {
	typ        string
	start      int
	body       int
	end        int
	uuid       string
	childStart int
}

func cr3Parse(j *job, data []byte, from, to int) ([]cr3Box, error) {
	var out []cr3Box
	p := from
	for p < to {
		if err := j.tick(); err != nil {
			return nil, err
		}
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
		b := cr3Box{typ: string(data[p+4 : p+8]), start: p, body: p + hdr, end: p + int(size), childStart: p + hdr}
		if b.typ == "uuid" {
			if b.end-b.body < 16 {
				return nil, fmt.Errorf("%w: CR3 uuid box at %d has no usertype", ErrMalformed, p)
			}
			b.uuid = hex.EncodeToString(data[b.body : b.body+16])
			b.childStart = b.body + 16
		}
		out = append(out, b)
		p = b.end
	}
	return out, nil
}

func cr3Child(boxes []cr3Box, typ string) (cr3Box, bool) {
	for _, b := range boxes {
		if b.typ == typ {
			return b, true
		}
	}
	return cr3Box{}, false
}

// cleanCR3 cleans a Canon CR3 file. See the comment at the top of this file.
func cleanCR3(j *job, data []byte) ([]byte, error) {
	s, err := cr3Run(j, data)
	if err != nil {
		return nil, err
	}
	return s.out, nil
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

// cr3Run runs the cleaner and returns its state: the output and every claim.
func cr3Run(j *job, data []byte) (*cr3State, error) {
	s := &cr3State{j: j, data: data, out: append([]byte(nil), data...)}
	top, err := cr3Parse(j, data, 0, len(data))
	if err != nil {
		return nil, err
	}
	if len(top) == 0 || top[0].typ != "ftyp" || top[0].end-top[0].body < 4 || string(data[top[0].body:top[0].body+4]) != "crx " {
		return nil, fmt.Errorf("%w: file does not start with a CR3 ftyp box (major brand crx)", ErrUnsupported)
	}
	var moov *cr3Box
	var mdat *cr3Box
	for i := range top {
		b := top[i]
		switch b.typ {
		case "ftyp":
			if err := s.fixedBox(b, cr3FTYP, KindStructure, "CR3 ftyp brands set to the tested values"); err != nil {
				return nil, err
			}
		case "moov":
			if moov != nil {
				return nil, fmt.Errorf("%w: CR3 has two moov boxes", ErrUnsupported)
			}
			moov = &top[i]
		case "mdat":
			if mdat != nil {
				return nil, fmt.Errorf("%w: CR3 has two mdat boxes", ErrUnsupported)
			}
			mdat = &top[i]
		case "uuid":
			if err := s.topUUID(b, data); err != nil {
				return nil, err
			}
		default:
			if err := s.claim(b.start, b.body); err != nil {
				return nil, err
			}
			if err := s.zeroListed(b.body, b.end, KindUnknownBlock, "CR3 top-level "+b.typ+" box payload zeroed"); err != nil {
				return nil, err
			}
		}
	}
	if moov == nil || mdat == nil {
		return nil, fmt.Errorf("%w: CR3 has no moov or mdat box", ErrUnsupported)
	}
	if err := s.moov(*moov); err != nil {
		return nil, err
	}
	if len(s.tracks) != 4 {
		return nil, fmt.Errorf("%w: CR3 has %d tracks; the tested layout has four", ErrUnsupported, len(s.tracks))
	}
	if err := s.mdat(*mdat); err != nil {
		return nil, err
	}
	s.account()
	if err := s.sameTIFFHeaders(); err != nil {
		return nil, err
	}
	return s, nil
}

// sameTIFFHeaders refuses a result that has a TIFF header the input did not have.
// A new header could be walked by a second pass that the first pass did not walk.
// A removed header is harmless: a dropped JPEG segment can hold one, and blocks the
// cleaner walked keep their header bytes.
func (s *cr3State) sameTIFFHeaders() error {
	sig := []byte("II*\x00")
	in := map[int]bool{}
	for _, i := range allIndexes(s.data, sig) {
		in[i] = true
	}
	for _, i := range allIndexes(s.out, sig) {
		if !in[i] {
			return fmt.Errorf("%w: CR3 cleaning would create a TIFF header; refused", ErrMalformed)
		}
	}
	return nil
}

// allIndexes returns every offset at which sep occurs in b.
func allIndexes(b, sep []byte) []int {
	var out []int
	for at := 0; ; {
		i := bytes.Index(b[at:], sep)
		if i < 0 {
			return out
		}
		out = append(out, at+i)
		at += i + 1
	}
}

// topUUID handles a top-level uuid box: the XMP packet and the preview JPEG are
// cleaned; any other uuid box is zeroed and listed.
func (s *cr3State) topUUID(b cr3Box, data []byte) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	switch b.uuid {
	case cr3UUIDXMP:
		return s.zeroListed(b.childStart, b.end, KindXMP, "CR3 XMP packet zeroed")
	case cr3UUIDPRVW:
		return s.preview(b)
	}
	return s.zeroListed(b.childStart, b.end, KindUnknownBlock, "CR3 unknown uuid box payload zeroed")
}

// preview claims the PRVW record header and cleans the preview JPEG after it.
func (s *cr3State) preview(b cr3Box) error {
	i := indexJPEG(s.data[b.childStart:b.end])
	if i < 0 {
		return s.zeroListed(b.childStart, b.end, KindThumbnail, "CR3 PRVW box without a JPEG zeroed")
	}
	start := b.childStart + i
	if err := s.claim(b.childStart, start); err != nil {
		return err
	}
	return s.cleanJPEG(start, b.end, "CR3 PRVW preview JPEG")
}

// moov walks the movie box: mvhd, the four tracks and the Canon uuid box.
func (s *cr3State) moov(b cr3Box) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, b.childStart, b.end)
	if err != nil {
		return err
	}
	for _, c := range kids {
		switch {
		case c.typ == "mvhd":
			if err := s.mvhd(c); err != nil {
				return err
			}
		case c.typ == "trak":
			if err := s.trak(c); err != nil {
				return err
			}
		case c.typ == "uuid" && c.uuid == cr3UUIDCMT:
			if err := s.canon(c); err != nil {
				return err
			}
		default:
			if err := s.claim(c.start, c.body); err != nil {
				return err
			}
			if err := s.zeroListed(c.body, c.end, KindUnknownBlock, "CR3 moov child "+c.typ+" payload zeroed"); err != nil {
				return err
			}
		}
	}
	return nil
}

// dates zeroes the creation and modification times of a full box (mvhd, tkhd, mdhd).
func (s *cr3State) dates(b cr3Box) error {
	if b.end-b.body < 4 {
		return fmt.Errorf("%w: CR3 %s is cut short", ErrMalformed, b.typ)
	}
	width := 8
	if s.data[b.body] == 1 {
		width = 16
	}
	if b.end-b.body < 4+width {
		return fmt.Errorf("%w: CR3 %s is cut short", ErrMalformed, b.typ)
	}
	if err := s.claim(b.start, b.body+4); err != nil {
		return err
	}
	if err := s.zeroListed(b.body+4, b.body+4+width, KindDates, "CR3 "+b.typ+" creation and modification times zeroed"); err != nil {
		return err
	}
	return s.claim(b.body+4+width, b.end)
}

// trak walks one track: tkhd, mdia, and any other child is zeroed and listed.
func (s *cr3State) trak(b cr3Box) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, b.childStart, b.end)
	if err != nil {
		return err
	}
	for _, c := range kids {
		switch c.typ {
		case "tkhd":
			idx := s.trackN
			s.trackN++
			if err := s.tkhd(c, idx); err != nil {
				return err
			}
		case "mdia":
			if err := s.mdia(c); err != nil {
				return err
			}
		default:
			if err := s.claim(c.start, c.body); err != nil {
				return err
			}
			if err := s.zeroListed(c.body, c.end, KindUnknownBlock, "CR3 trak child "+c.typ+" payload zeroed"); err != nil {
				return err
			}
		}
	}
	return nil
}

// mdia walks the media box: mdhd (dates), hdlr (the handler name zeroed), minf.
func (s *cr3State) mdia(b cr3Box) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, b.childStart, b.end)
	if err != nil {
		return err
	}
	for _, c := range kids {
		switch c.typ {
		case "mdhd":
			if err := s.dates(c); err != nil {
				return err
			}
		case "hdlr":
			// version and flags, pre_defined, handler_type and reserved: 24 bytes. The name after them is text.
			if err := s.hdlr(c); err != nil {
				return err
			}
			if err := s.zeroListed(c.body+24, c.end, KindSoftware, "CR3 hdlr handler name zeroed"); err != nil {
				return err
			}
		case "minf":
			if err := s.minf(c); err != nil {
				return err
			}
		default:
			if err := s.claim(c.start, c.body); err != nil {
				return err
			}
			if err := s.zeroListed(c.body, c.end, KindUnknownBlock, "CR3 mdia child "+c.typ+" payload zeroed"); err != nil {
				return err
			}
		}
	}
	return nil
}

// minf keeps the media header and data-reference boxes and walks the sample table.
func (s *cr3State) minf(b cr3Box) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, b.childStart, b.end)
	if err != nil {
		return err
	}
	for _, c := range kids {
		switch c.typ {
		case "vmhd":
			if err := s.fixedBox(c, cr3VMHD, KindStructure, "CR3 vmhd set to the tested value"); err != nil {
				return err
			}
		case "dinf":
			if err := s.dinf(c); err != nil {
				return err
			}
		case "smhd", "nmhd", "gmhd":
			if err := s.claim(c.start, c.end); err != nil {
				return err
			}
		case "stbl":
			if err := s.stbl(c); err != nil {
				return err
			}
		default:
			if err := s.claim(c.start, c.body); err != nil {
				return err
			}
			if err := s.zeroListed(c.body, c.end, KindUnknownBlock, "CR3 minf child "+c.typ+" payload zeroed"); err != nil {
				return err
			}
		}
	}
	return nil
}

// stbl keeps the sample table of a track and records its one sample. Only the
// tested layout is accepted: one sample, one chunk, one sample per chunk.
func (s *cr3State) stbl(b cr3Box) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, b.childStart, b.end)
	if err != nil {
		return err
	}
	tables := map[string]cr3Box{}
	for _, c := range kids {
		switch c.typ {
		case "stsd", "stts", "stsc", "stsz", "co64":
			tables[c.typ] = c
			if err := s.claim(c.start, c.end); err != nil {
				return err
			}
		default:
			if err := s.claim(c.start, c.body); err != nil {
				return err
			}
			if err := s.zeroListed(c.body, c.end, KindUnknownBlock, "CR3 stbl child "+c.typ+" payload zeroed"); err != nil {
				return err
			}
		}
	}
	for _, need := range []string{"stsd", "stts", "stsc", "stsz", "co64"} {
		if _, ok := tables[need]; !ok {
			return fmt.Errorf("%w: CR3 track has no %s table", ErrUnsupported, need)
		}
	}
	u32 := func(box cr3Box, at int) (uint32, error) {
		if box.end-box.body < at+4 {
			return 0, fmt.Errorf("%w: CR3 %s is cut short", ErrMalformed, box.typ)
		}
		return binary.BigEndian.Uint32(s.data[box.body+at:]), nil
	}
	stsd, stts, stsc, stsz, co := tables["stsd"], tables["stts"], tables["stsc"], tables["stsz"], tables["co64"]
	entries, err := u32(stsd, 4)
	if err != nil {
		return err
	}
	if entries != 1 || stsd.end-stsd.body < 16 {
		return fmt.Errorf("%w: CR3 track sample description count is %d; the tested layout has one", ErrUnsupported, entries)
	}
	format := string(s.data[stsd.body+12 : stsd.body+16])
	if format != "CRAW" && format != "CTMD" {
		return fmt.Errorf("%w: CR3 track sample format %q is not tested", ErrUnsupported, format)
	}
	if format == "CRAW" {
		esz, err := u32(stsd, 8)
		if err != nil {
			return err
		}
		if uint64(stsd.body)+8+uint64(esz) != uint64(stsd.end) {
			return fmt.Errorf("%w: CR3 CRAW sample entry does not fill the stsd box", ErrMalformed)
		}
		if err := s.craw(cr3Box{typ: "CRAW", start: stsd.body + 8, body: stsd.body + 16, end: stsd.end}); err != nil {
			return err
		}
	}
	if n, err := u32(stts, 4); err != nil || n != 1 {
		return fmt.Errorf("%w: CR3 track time table is not the one-sample layout", ErrUnsupported)
	}
	if n, err := u32(stsc, 4); err != nil || n != 1 {
		return fmt.Errorf("%w: CR3 track chunk table is not the one-chunk layout", ErrUnsupported)
	}
	if spc, err := u32(stsc, 12); err != nil || spc != 1 {
		return fmt.Errorf("%w: CR3 track has more than one sample per chunk", ErrUnsupported)
	}
	if n, err := u32(stsz, 8); err != nil || n != 1 {
		return fmt.Errorf("%w: CR3 track has more than one sample", ErrUnsupported)
	}
	if n, err := u32(co, 4); err != nil || n != 1 {
		return fmt.Errorf("%w: CR3 track has more than one chunk", ErrUnsupported)
	}
	size, err := u32(stsz, 4)
	if err != nil {
		return err
	}
	if size == 0 {
		if size, err = u32(stsz, 12); err != nil {
			return err
		}
	}
	off := binary.BigEndian.Uint64(s.data[co.body+8:])
	if off > uint64(len(s.data)) || uint64(size) > uint64(len(s.data))-off {
		return fmt.Errorf("%w: CR3 sample is past the end of the file", ErrMalformed)
	}
	s.tracks = append(s.tracks, cr3Track{format: format, off: int(off), size: int(size)})
	return nil
}

// canon walks the Canon uuid box: CMT1-4 are cleaned as TIFF blocks, THMB is
// zeroed, CCTP and CTBO (offset tables) are kept, and anything else is zeroed.
func (s *cr3State) canon(b cr3Box) error {
	if err := s.claim(b.start, b.childStart); err != nil {
		return err
	}
	kids, err := cr3Parse(s.j, s.data, b.childStart, b.end)
	if err != nil {
		return err
	}
	for _, c := range kids {
		switch c.typ {
		case "CMT1", "CMT2", "CMT3", "CMT4":
			if err := s.claim(c.start, c.body); err != nil {
				return err
			}
		}
		switch c.typ {
		case "CMT1":
			if err := s.cmt1(c); err != nil {
				return err
			}
		case "CMT2":
			if err := s.tiff(c, cr3CMT2Allow, KindStructure, "CR3 CMT2 Exif"); err != nil {
				return err
			}
		case "CMT3":
			if err := s.tiff(c, cr3MakerAllow, KindStructure, "CR3 CMT3 Canon maker note"); err != nil {
				return err
			}
			if err := s.zeroMakerElements(c); err != nil {
				return err
			}
		case "CMT4":
			if err := s.tiff(c, nil, KindGPS, "CR3 CMT4 GPS"); err != nil {
				return err
			}
		case "CCTP":
			if err := s.fixedBox(c, cr3CCTP, KindStructure, "CR3 CCTP set to the tested value"); err != nil {
				return err
			}
		case "CTBO":
			if err := s.ctbo(c); err != nil {
				return err
			}
		default:
			if err := s.claim(c.start, c.body); err != nil {
				return err
			}
			label := "CR3 Canon uuid child " + c.typ + " payload zeroed"
			kind := KindUnknownBlock
			if c.typ == "THMB" {
				label, kind = "CR3 THMB thumbnail zeroed", KindThumbnail
			}
			if err := s.zeroListed(c.body, c.end, kind, label); err != nil {
				return err
			}
		}
	}
	return nil
}

// cmt1 cleans the IFD0 block and checks the make and model against the tested bodies.
func (s *cr3State) cmt1(b cr3Box) error {
	from, to := b.body, b.end
	ents, _, err := cr3ReadIFD(s.data, from, to)
	if err != nil {
		return err
	}
	model := ""
	for _, e := range ents {
		if e.tag == 0x0110 && e.typ == 2 && e.size <= to-from {
			start := from + int(e.val)
			if e.size <= 4 {
				start = from + e.pos + 8
			}
			if start < from || e.size < 0 || start+e.size > to {
				return fmt.Errorf("%w: CR3 model name runs past its block", ErrMalformed)
			}
			model = strings.TrimRight(string(s.data[start:start+e.size]), "\x00")
		}
	}
	if !cr3TestedModels[model] {
		return fmt.Errorf("%w: Canon body %q is not in the list of bodies the LibRaw gate passed; the layout of an untested body is not known", ErrUnsupported, model)
	}
	return s.tiff(b, cr3CMT1Allow, KindDevice, "CR3 CMT1")
}

// cr3Ent is one IFD entry; pos is its offset from the TIFF start.
type cr3Ent struct {
	pos   int
	tag   uint16
	typ   uint16
	count uint32
	val   uint32
	size  int
}

// cr3ReadIFD parses the IFD0 of a little-endian TIFF block at [from, to). It
// returns the entries and the IFD table span, relative to from.
func cr3ReadIFD(data []byte, from, to int) ([]cr3Ent, cr3Span, error) {
	if to-from < 8 {
		return nil, cr3Span{}, fmt.Errorf("%w: CR3 TIFF block is cut short", ErrMalformed)
	}
	if string(data[from:from+2]) != "II" {
		return nil, cr3Span{}, fmt.Errorf("%w: CR3 TIFF block is not little-endian; that layout is not tested", ErrUnsupported)
	}
	if binary.LittleEndian.Uint16(data[from+2:]) != 42 {
		return nil, cr3Span{}, fmt.Errorf("%w: CR3 TIFF block has no magic 42", ErrMalformed)
	}
	ifd := uint64(binary.LittleEndian.Uint32(data[from+4:]))
	if ifd < 8 || uint64(from)+ifd+2 > uint64(to) {
		return nil, cr3Span{}, fmt.Errorf("%w: CR3 TIFF IFD offset is out of range", ErrMalformed)
	}
	at := from + int(ifd)
	n := int(binary.LittleEndian.Uint16(data[at:]))
	tableEnd := at + 2 + 12*n + 4
	if tableEnd > to {
		return nil, cr3Span{}, fmt.Errorf("%w: CR3 TIFF IFD runs past its block", ErrMalformed)
	}
	out := make([]cr3Ent, 0, n)
	for i := 0; i < n; i++ {
		p := at + 2 + 12*i
		e := cr3Ent{
			pos:   p - from,
			tag:   binary.LittleEndian.Uint16(data[p:]),
			typ:   binary.LittleEndian.Uint16(data[p+2:]),
			count: binary.LittleEndian.Uint32(data[p+4:]),
			val:   binary.LittleEndian.Uint32(data[p+8:]),
		}
		e.size = cr3TypeSize(e.typ) * int(e.count)
		out = append(out, e)
	}
	// The span is the entries only. Canon writers may place value data at the
	// next-IFD slot, so that slot is not part of the table.
	return out, cr3Span{at - from, at - from + 2 + 12*n}, nil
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

// tiff cleans one TIFF block [b.body, b.end) against an allow list: an entry is
// kept only if its tag, type and count are listed. Kept entries are compacted to
// the front of the IFD, the next-IFD pointer is zeroed (chained IFDs are not
// read), and the table after the kept entries is zeroed and listed. A kept
// value that points into the header or the table is refused.
func (s *cr3State) tiff(b cr3Box, allow map[uint16]cr3Allow, kind Kind, what string) error {
	from, to := b.body, b.end
	ents, table, err := cr3ReadIFD(s.data, from, to)
	if err != nil {
		return err
	}
	// The blocks found inside a colour record can all name one table.
	if err := s.j.reuse(int64(table.to - table.from)); err != nil {
		return err
	}
	if err := s.claim(from, from+8); err != nil {
		return err
	}
	ifdAt := from + table.from
	// The table window (three bytes before the entries through the next-IFD slot)
	// is written by this block. A TIFF header in that window belongs to another
	// block, so the block is refused rather than written over.
	for q := max(from, ifdAt-3); q < from+table.to+4 && q+4 <= to; q++ {
		if string(s.data[q:q+4]) == "II*\x00" {
			return fmt.Errorf("%w: %s IFD table overlaps another TIFF header; refused", ErrMalformed, what)
		}
	}
	var keep []cr3Ent
	removed := 0
	var spans []cr3Span
	for _, e := range ents {
		a, ok := allow[e.tag]
		if !ok || a.typ != e.typ || (a.count != 0 && a.count != e.count) {
			removed++
			continue
		}
		if e.size > 4 {
			lo := from + int(e.val)
			hi := lo + e.size
			if lo < from || hi > to || e.size < 0 {
				return fmt.Errorf("%w: %s tag %#x value runs past its block", ErrMalformed, what, e.tag)
			}
			if cr3Overlaps([]cr3Span{{from, from + 8}, {ifdAt, from + table.to}}, lo, hi) {
				return fmt.Errorf("%w: %s tag %#x value points into the TIFF header or IFD; refused", ErrMalformed, what, e.tag)
			}
			spans = append(spans, cr3Span{lo, hi})
		}
		keep = append(keep, e)
	}
	for _, sp := range spans {
		if err := s.claim(sp.from, sp.to); err != nil {
			return err
		}
	}
	// Compact: the kept entries, then the zeroed next-IFD pointer.
	binary.LittleEndian.PutUint16(s.out[ifdAt:], uint16(len(keep)))
	for i, e := range keep {
		dst := ifdAt + 2 + 12*i
		src := from + e.pos
		copy(s.out[dst:dst+12], s.data[src:src+12])
	}
	nextAt := ifdAt + 2 + 12*len(keep)
	entriesEnd := from + table.to
	// The next-IFD pointer is kept as it is and moves with the compacted entries.
	// Its target is not followed: whatever it names is zeroed unless a decision keeps it.
	if err := s.claim(ifdAt, nextAt+4); err != nil {
		return err
	}
	if nextAt != entriesEnd {
		copy(s.out[nextAt:nextAt+4], s.data[entriesEnd:entriesEnd+4])
	}
	// Compaction can move bytes so that they form a TIFF header. The second pass
	// would then refuse this file, so the first pass refuses it too.
	for q := max(from, ifdAt-3); q < nextAt+4 && q+4 <= to; q++ {
		if string(s.out[q:q+4]) == "II*\x00" {
			return fmt.Errorf("%w: %s compacted IFD would hold a TIFF header; refused", ErrMalformed, what)
		}
	}
	// Old entry slots past the kept ones are not cleared here: they are unclaimed,
	// so the final accounting zeroes them.
	if removed > 0 {
		s.j.remove(kind, fmt.Sprintf("%s entries not on the keep list dropped", what), removed)
	}
	if len(keep) > 0 {
		s.j.keep(kind, fmt.Sprintf("%s entries kept", what), len(keep))
	}
	return nil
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

// nestedTIFF cleans each little-endian TIFF block that starts in bytes of
// [from, to) that no decision has claimed. Each one is read to the end of its
// record with the given allow list.
func (s *cr3State) nestedTIFF(from, to int, allow map[uint16]cr3Allow, what string) error {
	for q := from; q+8 <= to; q++ {
		// The signature is compared first: looking through the claims for every byte
		// takes minutes on a file with many records.
		if string(s.data[q:q+4]) != "II*\x00" || cr3Overlaps(s.claims, q, q+8) {
			continue
		}
		if err := s.j.tick(); err != nil {
			return err
		}
		if err := s.tiff(cr3Box{body: q, end: to}, allow, KindStructure, what); err != nil {
			return err
		}
		q += 7
	}
	return nil
}

// mdat claims the header, each track's sample, and cleans the samples that are
// JPEG (track 0) or colour records (track 3). The samples must not overlap any
// region claimed before.
func (s *cr3State) mdat(b cr3Box) error {
	if err := s.claim(b.start, b.body); err != nil {
		return err
	}
	for i, t := range s.tracks {
		if t.off < b.body || t.off+t.size > b.end {
			return fmt.Errorf("%w: CR3 track %d sample is not inside mdat", ErrUnsupported, i)
		}
		if cr3Overlaps(s.claims, t.off, t.off+t.size) {
			return fmt.Errorf("%w: CR3 track %d sample overlaps a region the cleaner changes", ErrMalformed, i)
		}
		// Only the raw tracks are claimed whole. The JPEG and the colour records
		// claim the parts their decisions cover, so their dropped bytes are zeroed.
		if i == 1 || i == 2 {
			if err := s.claim(t.off, t.off+t.size); err != nil {
				return err
			}
		}
	}
	first := s.tracks[0]
	if err := s.cleanJPEG(first.off, first.off+first.size, "CR3 JPEG track"); err != nil {
		return err
	}
	return s.ctmd(s.tracks[3])
}

// ctmd walks the timed-metadata records. Colour records keep their prefix and
// their TIFF block, cleaned against the colour allow list. Other records are
// zeroed and listed by type.
func (s *cr3State) ctmd(t cr3Track) error {
	if t.format != "CTMD" {
		return fmt.Errorf("%w: CR3 fourth track is %q, not CTMD", ErrUnsupported, t.format)
	}
	end := t.off + t.size
	p := t.off
	for p < end {
		if end-p < 8 {
			break // trailing bytes are not a record: left unclaimed, so they are zeroed
		}
		rs := int(binary.LittleEndian.Uint32(s.data[p:]))
		rt := binary.LittleEndian.Uint32(s.data[p+4:])
		if rs < 8 || p+rs > end {
			break // trailing bytes: left unclaimed, so they are zeroed
		}
		if err := s.claim(p, p+8); err != nil {
			return err
		}
		if cr3ColourTypes[rt] {
			if rs < 20 {
				return fmt.Errorf("%w: CTMD colour record is cut short", ErrMalformed)
			}
			if string(s.data[p+20:p+24]) != "II*\x00" {
				return fmt.Errorf("%w: CTMD colour record has no TIFF block at the expected place", ErrUnsupported)
			}
			if err := s.claim(p+8, p+20); err != nil {
				return err
			}
			if err := s.tiff(cr3Box{body: p + 20, end: p + rs}, cr3ColourAllow, KindStructure, "CR3 CTMD colour record"); err != nil {
				return err
			}
			// Colour records can hold further TIFF blocks (Canon maker-note
			// directories) that IFD0 does not reference. They are found in the bytes
			// nothing has claimed yet and cleaned with the maker-note rules.
			if err := s.nestedTIFF(p+20, p+rs, cr3MakerAllow, "CR3 CTMD nested maker-note block"); err != nil {
				return err
			}
		} else if err := s.zeroListed(p+8, p+rs, KindUnknownBlock, fmt.Sprintf("CR3 CTMD record type %#x zeroed", rt)); err != nil {
			return err
		}
		p += rs
	}
	return nil
}

// cleanJPEG cleans the JPEG in [start, end). Segment payloads of APP1-APP13,
// APP15 and COM are zeroed and listed; APP0 (JFIF), APP2 with an ICC profile and
// APP14 (Adobe) are kept, as are the tables, frame and scan headers and the
// entropy-coded data. The segment lengths never change. Bytes after the end
// marker are not claimed and so are zeroed by the account.
func (s *cr3State) cleanJPEG(start, end int, what string) error {
	d := s.data
	if end > len(d) || start+2 > end || d[start] != 0xff || d[start+1] != 0xd8 {
		return fmt.Errorf("%w: %s is not a JPEG", ErrMalformed, what)
	}
	if err := s.claim(start, start+2); err != nil {
		return err
	}
	p := start + 2
	zeroed, kept := 0, 0
	for {
		if p >= end {
			return fmt.Errorf("%w: %s has no end marker", ErrMalformed, what)
		}
		if d[p] != 0xff {
			return fmt.Errorf("%w: %s has a byte where a marker should be", ErrMalformed, what)
		}
		for p+1 < end && d[p+1] == 0xff {
			p++
		}
		if p+1 >= end {
			return fmt.Errorf("%w: %s is cut short", ErrMalformed, what)
		}
		m := d[p+1]
		switch {
		case m == 0xd9:
			return s.claim(p, p+2)
		case m == 0x01 || m == 0xd8 || (m >= 0xd0 && m <= 0xd7):
			if err := s.claim(p, p+2); err != nil {
				return err
			}
			p += 2
			continue
		}
		if p+4 > end {
			return fmt.Errorf("%w: %s segment is cut short", ErrMalformed, what)
		}
		ln := int(binary.BigEndian.Uint16(d[p+2:]))
		if ln < 2 || p+2+ln > end {
			return fmt.Errorf("%w: %s segment length is out of range", ErrMalformed, what)
		}
		if m == 0xda {
			if err := s.claim(p, p+2+ln); err != nil {
				return err
			}
			q := p + 2 + ln
			for q+1 < end {
				if d[q] == 0xff && d[q+1] != 0x00 && !(d[q+1] >= 0xd0 && d[q+1] <= 0xd7) && d[q+1] != 0xff {
					break
				}
				q++
			}
			if err := s.claim(p+2+ln, q); err != nil {
				return err
			}
			p = q
			continue
		}
		payload := d[p+4 : p+2+ln]
		keepSeg := (m == 0xe0 && strings.HasPrefix(string(payload), "JFIF\x00")) ||
			(m == 0xe2 && strings.HasPrefix(string(payload), "ICC_PROFILE\x00")) ||
			(m == 0xee && strings.HasPrefix(string(payload), "Adobe"))
		if m == 0xe0 && keepSeg && len(payload) > jfifFields+2 {
			kept++
			tail := p + 4 + jfifFields
			if err := s.claim(p, tail); err != nil {
				return err
			}
			if err := s.zeroListed(tail, p+2+ln, KindThumbnail, what+" JFIF thumbnail zeroed"); err != nil {
				return err
			}
		} else if keepSeg {
			kept++
			if err := s.claim(p, p+2+ln); err != nil {
				return err
			}
		} else if (m >= 0xe0 && m <= 0xef) || m == 0xfe {
			if err := s.claim(p, p+4); err != nil {
				return err
			}
			if err := s.zeroListed(p+4, p+2+ln, KindDevice, what+" segment "+fmt.Sprintf("%#x", m)+" payload zeroed"); err != nil {
				return err
			}
			zeroed++
		} else {
			kept++
			if err := s.claim(p, p+2+ln); err != nil {
				return err
			}
		}
		p += 2 + ln
	}
}

// account zeroes every byte that no decision claimed and lists how many
// non-zero bytes that was.
func (s *cr3State) account() {
	sort.Slice(s.claims, func(i, j int) bool { return s.claims[i].from < s.claims[j].from })
	pos, unref := 0, 0
	zeroGap := func(from, to int) {
		for i := from; i < to; i++ {
			if s.data[i] != 0 {
				unref++
			}
		}
		clear(s.out[from:to])
	}
	for _, c := range s.claims {
		if c.from > pos {
			zeroGap(pos, c.from)
		}
		if c.to > pos {
			pos = c.to
		}
	}
	if pos < len(s.data) {
		zeroGap(pos, len(s.data))
	}
	if unref > 0 {
		s.j.remove(KindUnknownBlock, "CR3 bytes that no box or table refers to (non-zero bytes zeroed)", unref)
	}
}
