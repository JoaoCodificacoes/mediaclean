package clean

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
)

// TIFF cleaner. Classic TIFF (42) and BigTIFF (43), both byte orders, one or
// more pages, SubIFDs, stripped or tiled images, any compression.
//
// The file is parsed into its IFD tree and then rebuilt. Only tags on the
// allow-list are written; every other tag is dropped and reported. The image
// data a page references is copied once, in the order it is first used, so
// nothing between structures survives. Compressed strips are copied unchanged
// and never decoded. Uncompressed strips are cut to the bytes their rows need.
//
// Refused: camera raw files built on TIFF (DNG, CR2, NEF, ARW, ORF, RW2, PEF,
// SRW), old-style JPEG in TIFF (compression 6), JPEG tables, and any structure
// that cannot be read exactly.

// TIFF tag numbers the cleaner reads or rewrites.
const (
	tiffTagNewSubfileType = 254
	tiffTagOrientation    = 274
	tiffTagStripOffsets   = 273
	tiffTagStripCounts    = 279
	tiffTagTileOffsets    = 324
	tiffTagTileCounts     = 325
	tiffTagSubIFDs        = 330
	tiffTagICC            = 34675
	tiffTagExifIFD        = 34665
	tiffTagGPSIFD         = 34853
	tiffTagInterop        = 40965
	tiffTagJPEGTables     = 347
	tiffTagDNGVersion     = 50706
	tiffTagCFAPattern     = 33422
	tiffTagCFARepeat      = 33421
	tiffTagMake           = 271
	tiffTagWidth          = 256
	tiffTagLength         = 257
	tiffTagBitsPerSample  = 258
	tiffTagCompression    = 259
	tiffTagSamples        = 277
	tiffTagRowsPerStrip   = 278
	tiffTagPlanar         = 284
	tiffTagTileWidth      = 322
	tiffTagTileLength     = 323
)

// tiffKeepTags are copied unchanged. They describe how to decode and display
// the picture (layout, sample format, colour interpretation, transparency,
// resolution, clip path). None names a person, a device or a time.
var tiffKeepTags = keySet([]uint16{254, 256, 257, 258, 259, 262, 263, 264, 265, 266, 277, 278, 280, 281, 282, 283, 284, 290, 291, 292, 293, 296, 297, 301, 317, 318, 319, 320, 321, 322, 323, 332, 334, 336, 338, 339, 340, 341, 342, 343, 344, 345, 346, 529, 530, 531, 532, 42113})

// tiffDropKinds names each tag that is dropped, and why. Tags not listed here
// or in tiffKeepTags are unknown or private and are dropped as unknown blocks.
// tiffDropRow names a dropped tag, its report kind and its name.
type tiffDropRow struct {
	tag  uint16
	kind Kind
	name string
}

// tiffDropRows is the table of dropped tags. tiffDropKinds is built from it.
var tiffDropRows = []tiffDropRow{
	{255, KindStructure, "SubfileType"},
	{269, KindComment, "DocumentName"},
	{270, KindComment, "ImageDescription"},
	{271, KindDevice, "Make"},
	{272, KindDevice, "Model"},
	{285, KindComment, "PageName"},
	{286, KindStructure, "XPosition"},
	{287, KindStructure, "YPosition"},
	{288, KindStructure, "FreeOffsets"},
	{289, KindStructure, "FreeByteCounts"},
	{305, KindSoftware, "Software"},
	{306, KindDates, "DateTime"},
	{315, KindAuthor, "Artist"},
	{316, KindDevice, "HostComputer"},
	{327, KindComment, "CleanFaxData"},
	{333, KindComment, "InkNames"},
	{337, KindComment, "TargetPrinter"},
	{513, KindThumbnail, "JPEGInterchangeFormat (embedded thumbnail)"},
	{514, KindThumbnail, "JPEGInterchangeFormatLength (embedded thumbnail)"},
	{512, KindStructure, "JPEGProc"},
	{515, KindStructure, "JPEGQTables"},
	{516, KindStructure, "JPEGDCTables"},
	{517, KindStructure, "JPEGACTables"},
	{518, KindStructure, "JPEGLosslessPredictors"},
	{519, KindStructure, "JPEGPointTransforms"},
	{520, KindStructure, "JPEGRestartInterval"},
	{700, KindXMP, "XMP packet"},
	{33432, KindAuthor, "Copyright"},
	{32781, KindProvenance, "ImageID"},
	{33723, KindIPTC, "IPTC data"},
	{34377, KindUserData, "Photoshop image resources"},
	{37724, KindUserData, "ImageSourceData"},
	{42016, KindProvenance, "ImageUniqueID"},
	{42112, KindTags, "GDAL metadata"},
	{50341, KindDevice, "PrintImageMatching"},
	{40091, KindComment, "Windows XP title"},
	{40092, KindComment, "Windows XP comment"},
	{40093, KindAuthor, "Windows XP author"},
	{40094, KindTags, "Windows XP keywords"},
	{40095, KindComment, "Windows XP subject"},
	{33550, KindGPS, "GeoTIFF ModelPixelScale"},
	{33922, KindGPS, "GeoTIFF ModelTiepoint"},
	{34264, KindGPS, "GeoTIFF ModelTransformation"},
	{34735, KindGPS, "GeoTIFF GeoKeyDirectory"},
	{34736, KindGPS, "GeoTIFF GeoDoubleParams"},
	{34737, KindGPS, "GeoTIFF GeoAsciiParams"},
}

// tiffDropKinds maps each dropped tag to its kind and name.
var tiffDropKinds = func() map[uint16]tiffDropRow {
	m := make(map[uint16]tiffDropRow, len(tiffDropRows))
	for _, r := range tiffDropRows {
		m[r.tag] = r
	}
	return m
}()

// tiffRaw is one IFD entry as read from the file. val is the value bytes, a view
// into the input, in the file's byte order.
type tiffRaw struct {
	tag, typ uint16
	count    uint64
	val      []byte
}

// tiffIFD is one parsed IFD. next is the next IFD of its chain, subs are the
// heads of its SubIFD chains, and priv holds the Exif, GPS and interoperability
// IFDs, which are dropped whole and reported.
type tiffIFD struct {
	where string
	off   int
	ents  []tiffRaw
	next  *tiffIFD
	subs  []*tiffIFD
	priv  []tiffPriv
}

// tiffPriv is an Exif, GPS or interoperability IFD.
type tiffPriv struct {
	name string
	ents []tiffRaw
}

// tiffSpan is a byte range [from, to) of the input that the structure uses.
type tiffSpan struct{ from, to int }

// tiffParser reads the file and records every byte range the structure uses.
type tiffParser struct {
	j      *job
	b      []byte
	bo     binary.ByteOrder
	big    bool
	hdrLen int
	cov    []tiffSpan
	seen   map[int]bool
	// camera is set when a tag or the Make shows a camera raw file.
	camera string
	// dng is set when a page has DNGVersion; the file is then cleaned by the DNG keep list.
	dng bool
}

// cleanTIFF checks the TIFF, rebuilds it from the allow-list and returns it.
func cleanTIFF(j *job, data []byte) ([]byte, error) {
	if len(data) >= 10 && string(data[8:10]) == "CR" && string(data[0:4]) == "II*\x00" {
		return cleanCR2(j, data) // Canon CR2: cleaned in place, see cr2.go
	}
	if isSonyARW(data) {
		return cleanARW(j, data) // Sony ARW: cleaned in place, see arw.go
	}
	p, err := newTIFFParser(j, data)
	if err != nil {
		return nil, err
	}
	top, err := p.parseChain(p.firstIFD(), "page", 0)
	if err != nil {
		return nil, err
	}
	if p.dng && p.camera == "sensor (CFA)" {
		p.camera = "" // a DNG has CFA tags by design; it is cleaned by the DNG keep list
	}
	if p.camera != "" {
		return nil, fmt.Errorf("%w: %s camera raw file (TIFF based); it is not cleaned as a plain TIFF", ErrUnsupported, p.camera)
	}
	if err := p.reportUnusedBytes(); err != nil {
		return nil, err
	}
	r := &tiffRebuild{j: j, data: data, bo: p.bo, big: p.big, dng: p.dng}
	return r.rebuild(top)
}

// newTIFFParser checks the header and the camera raw signatures that use magic
// numbers other than 42 and 43.
func newTIFFParser(j *job, data []byte) (*tiffParser, error) {
	p := &tiffParser{j: j, b: data, seen: map[int]bool{}}
	if len(data) < 8 {
		return nil, fmt.Errorf("%w: TIFF header is truncated", ErrMalformed)
	}
	switch string(data[0:2]) {
	case "II":
		p.bo = binary.LittleEndian
	case "MM":
		p.bo = binary.BigEndian
	default:
		return nil, fmt.Errorf("%w: TIFF byte-order mark is not II or MM", ErrMalformed)
	}
	if m := string(data[0:4]); m == "IIRO" || m == "IIRS" || m == "MMOR" {
		return nil, fmt.Errorf("%w: Olympus ORF camera raw file", ErrUnsupported)
	}
	if string(data[0:4]) == "IIU\x00" {
		return nil, fmt.Errorf("%w: Panasonic RW2 camera raw file", ErrUnsupported)
	}
	if len(data) >= 10 && string(data[8:10]) == "CR" && string(data[0:4]) == "II*\x00" {
		return nil, fmt.Errorf("%w: Canon CR2 camera raw file", ErrUnsupported)
	}
	switch p.bo.Uint16(data[2:4]) {
	case 42:
		p.hdrLen = 8
	case 43:
		if len(data) < 16 || p.bo.Uint16(data[4:6]) != 8 || p.bo.Uint16(data[6:8]) != 0 {
			return nil, fmt.Errorf("%w: bad BigTIFF header", ErrMalformed)
		}
		p.big = true
		p.hdrLen = 16
	default:
		return nil, fmt.Errorf("%w: TIFF version is not 42 or 43", ErrUnsupported)
	}
	p.cover(0, p.hdrLen)
	return p, nil
}

// firstIFD returns the offset of IFD0.
func (p *tiffParser) firstIFD() int {
	if p.big {
		return int(p.bo.Uint64(p.b[8:16]))
	}
	return int(p.bo.Uint32(p.b[4:8]))
}

// countSize, entSize and offSize are the field sizes of this file.
func (p *tiffParser) countSize() int {
	if p.big {
		return 8
	}
	return 2
}

func (p *tiffParser) entSize() int {
	if p.big {
		return 20
	}
	return 12
}

func (p *tiffParser) offSize() int {
	if p.big {
		return 8
	}
	return 4
}

// readOff reads one offset field at off.
func (p *tiffParser) readOff(off int) uint64 {
	if p.big {
		return p.bo.Uint64(p.b[off:])
	}
	return uint64(p.bo.Uint32(p.b[off:]))
}

// cover records that the byte range [from, from+n) is part of the structure.
func (p *tiffParser) cover(from, n int) {
	p.cov = append(p.cov, tiffSpan{from, from + n})
}

// coverPadded records a value or strip like cover, and also the one zero byte
// that TIFF writers add after an odd-length block to keep the next offset even.
// Only a zero byte counts: any other unused byte is still reported.
func (p *tiffParser) coverPadded(from, n int) {
	p.cover(from, n)
	if n%2 == 1 && from+n < len(p.b) && p.b[from+n] == 0 {
		p.cover(from+n, 1)
	}
}

// tiffTypeSize is the size of one value of a TIFF type, 0 for unknown types.
func tiffTypeSize(typ uint16) int {
	switch typ {
	case 1, 2, 6, 7:
		return 1
	case 3, 8:
		return 2
	case 4, 9, 11, 13:
		return 4
	case 5, 10, 12, 16, 17, 18:
		return 8
	}
	return 0
}

// readIFD reads the entries of the IFD at off and returns them with the next
// IFD offset. Every offset and size is checked against the file first.
func (p *tiffParser) readIFD(off int) ([]tiffRaw, uint64, error) {
	if err := p.j.tick(); err != nil {
		return nil, 0, err
	}
	cs, es, os := p.countSize(), p.entSize(), p.offSize()
	if off < p.hdrLen || off > len(p.b)-cs {
		return nil, 0, fmt.Errorf("%w: IFD offset %d is outside the file", ErrMalformed, off)
	}
	var n uint64
	if p.big {
		n = p.bo.Uint64(p.b[off:])
	} else {
		n = uint64(p.bo.Uint16(p.b[off:]))
	}
	if n > uint64(p.j.opts.MaxEntries) {
		return nil, 0, fmt.Errorf("%w: IFD has %d entries", ErrLimit, n)
	}
	tableLen := cs + int(n)*es + os
	if off > len(p.b)-tableLen {
		return nil, 0, fmt.Errorf("%w: IFD runs past the end of the file", ErrMalformed)
	}
	// IFDs can overlap, so the same entries can be read once for each IFD.
	if err := p.j.reuse(int64(tableLen)); err != nil {
		return nil, 0, err
	}
	ents := make([]tiffRaw, 0, n)
	for i := 0; i < int(n); i++ {
		e := off + cs + i*es
		tag := p.bo.Uint16(p.b[e:])
		typ := p.bo.Uint16(p.b[e+2:])
		var cnt uint64
		vf := e + 8
		if p.big {
			cnt = p.bo.Uint64(p.b[e+4:])
			vf = e + 12
		} else {
			cnt = uint64(p.bo.Uint32(p.b[e+4:]))
		}
		sz := tiffTypeSize(typ)
		if sz == 0 {
			return nil, 0, fmt.Errorf("%w: unknown TIFF value type %d", ErrMalformed, typ)
		}
		if cnt > uint64(len(p.b)) {
			return nil, 0, fmt.Errorf("%w: entry %d is larger than the file", ErrMalformed, tag)
		}
		total := int(cnt) * sz
		var val []byte
		if total <= os {
			val = p.b[vf : vf+total]
		} else {
			voff := p.readOff(vf)
			if voff > uint64(len(p.b)) || uint64(total) > uint64(len(p.b))-voff {
				return nil, 0, fmt.Errorf("%w: value of entry %d runs past the end of the file", ErrMalformed, tag)
			}
			// Entries can all name the same value, which is read and written once for each.
			if err := p.j.reuse(int64(total)); err != nil {
				return nil, 0, err
			}
			val = p.b[voff : voff+uint64(total)]
			p.coverPadded(int(voff), total)
		}
		ents = append(ents, tiffRaw{tag: tag, typ: typ, count: cnt, val: val})
	}
	next := p.readOff(off + tableLen - os)
	p.cover(off, tableLen)
	return ents, next, nil
}

// parseChain reads a chain of IFDs starting at off, following each next pointer.
// Every IFD is visited once, so a loop is refused.
func (p *tiffParser) parseChain(off int, where string, depth int) (*tiffIFD, error) {
	if depth > p.j.opts.MaxDepth {
		return nil, fmt.Errorf("%w: IFD nesting deeper than %d", ErrLimit, p.j.opts.MaxDepth)
	}
	var head, prev *tiffIFD
	for idx := 1; off != 0; idx++ {
		if off < 0 || off >= len(p.b) || p.seen[off] {
			return nil, fmt.Errorf("%w: IFD chain points back or outside the file", ErrMalformed)
		}
		p.seen[off] = true
		ents, next, err := p.readIFD(off)
		if err != nil {
			return nil, err
		}
		n := &tiffIFD{where: fmt.Sprintf("%s %d", where, idx), off: off, ents: ents}
		if err := p.parseChildren(n, depth); err != nil {
			return nil, err
		}
		// The camera check comes first: a raw file names its sensor before any
		// strip reason, so a CFA file with old-style JPEG strips is refused as raw.
		if err := p.checkCamera(n, depth, idx); err != nil {
			return nil, err
		}
		if err := p.checkStrips(n); err != nil {
			return nil, err
		}
		if head == nil {
			head = n
		} else {
			prev.next = n
		}
		prev = n
		if next > uint64(len(p.b)) {
			return nil, fmt.Errorf("%w: next IFD offset is outside the file", ErrMalformed)
		}
		off = int(next)
	}
	if head == nil {
		return nil, fmt.Errorf("%w: no IFD", ErrMalformed)
	}
	return head, nil
}

// parseChildren reads the SubIFD chains and the Exif, GPS and interoperability
// IFDs that a page points to.
func (p *tiffParser) parseChildren(n *tiffIFD, depth int) error {
	for _, e := range n.ents {
		switch e.tag {
		case tiffTagSubIFDs:
			for _, v := range p.uints(e) {
				sub, err := p.parseChain(int(v), n.where+" SubIFD", depth+1)
				if err != nil {
					return err
				}
				n.subs = append(n.subs, sub)
			}
		case tiffTagExifIFD, tiffTagGPSIFD, tiffTagInterop:
			if err := p.parsePriv(n, e, depth); err != nil {
				return err
			}
		}
	}
	return nil
}

// parsePriv reads one Exif, GPS or interoperability IFD. It is dropped entirely.
// The Exif IFD may point to an interoperability IFD, which is read too.
func (p *tiffParser) parsePriv(n *tiffIFD, ptr tiffRaw, depth int) error {
	if depth > p.j.opts.MaxDepth {
		return fmt.Errorf("%w: IFD nesting deeper than %d", ErrLimit, p.j.opts.MaxDepth)
	}
	vals := p.uints(ptr)
	if len(vals) != 1 {
		return fmt.Errorf("%w: pointer to a private IFD is malformed", ErrMalformed)
	}
	off := int(vals[0])
	if off < 0 || off >= len(p.b) || p.seen[off] {
		return fmt.Errorf("%w: private IFD points back or outside the file", ErrMalformed)
	}
	p.seen[off] = true
	ents, _, err := p.readIFD(off)
	if err != nil {
		return err
	}
	name := map[uint16]string{tiffTagExifIFD: "Exif IFD", tiffTagGPSIFD: "GPS IFD", tiffTagInterop: "interoperability IFD"}[ptr.tag]
	n.priv = append(n.priv, tiffPriv{name: n.where + " " + name, ents: ents})
	for _, e := range ents {
		if e.tag == tiffTagInterop && ptr.tag == tiffTagExifIFD {
			if err := p.parsePriv(n, e, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkStrips covers the image data each page references and checks that the
// offset and count lists agree and that the data lies inside the file.
func (p *tiffParser) checkStrips(n *tiffIFD) error {
	offs, counts, err := p.stripRefs(n)
	if err != nil {
		return err
	}
	// Pages can share one table, and each of its strips is then checked and written again.
	// A strip takes two numbers here and two in the list of covered bytes.
	if err := p.j.reuse(int64(32 * len(offs))); err != nil {
		return err
	}
	for i := range offs {
		if offs[i] > uint64(len(p.b)) || counts[i] > uint64(len(p.b))-offs[i] {
			return fmt.Errorf("%w: image data of %s runs past the end of the file", ErrMalformed, n.where)
		}
		p.coverPadded(int(offs[i]), int(counts[i]))
	}
	return nil
}

// stripRefs returns the offset and byte count of each strip or tile of a page.
func (p *tiffParser) stripRefs(n *tiffIFD) ([]uint64, []uint64, error) {
	ot, ct := uint16(tiffTagStripOffsets), uint16(tiffTagStripCounts)
	if _, ok := n.get(tiffTagTileOffsets); ok {
		ot, ct = tiffTagTileOffsets, tiffTagTileCounts
	}
	oe, okO := n.get(ot)
	ce, okC := n.get(ct)
	if !okO || !okC {
		return nil, nil, nil
	}
	offs, counts := p.uints(oe), p.uints(ce)
	if len(offs) != len(counts) {
		return nil, nil, fmt.Errorf("%w: strip offsets and byte counts of %s differ in number", ErrMalformed, n.where)
	}
	return offs, counts, nil
}

// checkCamera looks at the tags of a page for the signs of a camera raw file.
func (p *tiffParser) checkCamera(n *tiffIFD, depth, idx int) error {
	if _, ok := n.get(tiffTagDNGVersion); ok {
		p.dng = true
	}
	if _, ok := n.get(tiffTagCFAPattern); ok {
		p.setCamera("sensor (CFA)")
	}
	if _, ok := n.get(tiffTagCFARepeat); ok {
		p.setCamera("sensor (CFA)")
	}
	// The maker is not a reason: an ordinary TIFF made by a camera maker's software
	// has no sensor data and is cleaned. Vendor raw formats with a TIFF structure
	// carry the DNG or CFA tags above, or a magic that the parser checks.
	return nil
}

// setCamera records the first reason a file looks like a camera raw file, so
// the most specific reason (DNG, CFA data) is the one reported.
func (p *tiffParser) setCamera(reason string) {
	if p.camera == "" {
		p.camera = reason
	}
}

// reportUnusedBytes lists the bytes of the file that no structure uses: data
// before the first IFD, between structures, and after the last one. The
// bytes are removed, so they are reported.
func (p *tiffParser) reportUnusedBytes() error {
	spans := append([]tiffSpan(nil), p.cov...)
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	covered := 0
	end := -1
	for _, s := range spans {
		from, to := s.from, s.to
		if from < end {
			from = end
		}
		if to <= from {
			continue
		}
		covered += to - from
		end = to
	}
	if unused := len(p.b) - covered; unused > 0 {
		p.j.remove(KindTrailing, "bytes the TIFF structure does not use", unused)
	}
	return nil
}

// get returns the first entry with tag.
func (n *tiffIFD) get(tag uint16) (tiffRaw, bool) {
	for _, e := range n.ents {
		if e.tag == tag {
			return e, true
		}
	}
	return tiffRaw{}, false
}

// uints returns the values of an integer entry. Other types give nil.
func (p *tiffParser) uints(e tiffRaw) []uint64 {
	sz := tiffTypeSize(e.typ)
	switch e.typ {
	case 1, 3, 4, 13, 16, 18:
	default:
		return nil
	}
	out := make([]uint64, 0, e.count)
	for i := uint64(0); i+uint64(sz) <= uint64(len(e.val)); i += uint64(sz) {
		v := e.val[i : i+uint64(sz)]
		switch sz {
		case 1:
			out = append(out, uint64(v[0]))
		case 2:
			out = append(out, uint64(p.bo.Uint16(v)))
		case 4:
			out = append(out, uint64(p.bo.Uint32(v)))
		case 8:
			out = append(out, p.bo.Uint64(v))
		}
	}
	return out
}

// first returns the first integer value of an entry, or def when absent.
func (p *tiffParser) first(n *tiffIFD, tag uint16, def uint64) uint64 {
	e, ok := n.get(tag)
	if !ok {
		return def
	}
	v := p.uints(e)
	if len(v) == 0 {
		return def
	}
	return v[0]
}

// cleanJPEGTables cleans the JPEGTables tag of a JPEG-in-TIFF file. The tables
// are a JPEG stream without a frame or scan: only quantisation (DQT) and Huffman
// (DHT) tables are kept. Application and comment segments are dropped and
// reported. Any other marker refuses the file, because the tables are shared by
// every strip and cannot be checked piecewise.
func cleanJPEGTables(j *job, data []byte) ([]byte, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, fmt.Errorf("%w: JPEG tables do not start with a JPEG start marker", ErrMalformed)
	}
	out := []byte{0xFF, 0xD8}
	pos := 2
	for {
		if err := j.tick(); err != nil {
			return nil, err
		}
		marker, next, err := readMarker(data, pos)
		if err != nil {
			return nil, err
		}
		pos = next
		if marker == 0xD9 {
			return append(out, 0xFF, 0xD9), nil
		}
		if pos+2 > len(data) {
			return nil, fmt.Errorf("%w: truncated JPEG table segment", ErrMalformed)
		}
		segLen := int(be16mustOK(data, pos))
		if segLen < 2 || pos+segLen > len(data) {
			return nil, fmt.Errorf("%w: JPEG table segment length is wrong", ErrMalformed)
		}
		body := data[pos+2 : pos+segLen]
		switch {
		case marker == 0xDB || marker == 0xC4:
			out = appendSegment(out, marker, body)
		case marker >= 0xE0 && marker <= 0xEF:
			j.remove(KindUserData, "JPEG table application segment APP"+fmt.Sprint(marker-0xE0), 1)
		case marker == 0xFE:
			j.remove(KindComment, "JPEG table comment segment", 1)
		default:
			return nil, fmt.Errorf("%w: unexpected JPEG marker 0x%02X in JPEG tables", ErrMalformed, marker)
		}
		pos += segLen
	}
}

// tiffRebuild writes the cleaned file.
type tiffRebuild struct {
	dng   bool
	j     *job
	data  []byte
	bo    binary.ByteOrder
	big   bool
	blobs []tiffBlob
	// blobIdx maps an image data range (offset, length) to its blob.
	blobIdx map[[2]uint64]int
	// copied is the number of bytes of image data written so far.
	copied int
	ifds   []*tiffOut
}

// tiffBlob is image data written to the output.
type tiffBlob struct {
	data []byte
	off  int
}

// tiffOut is one IFD of the output.
type tiffOut struct {
	ents []tiffOutEnt
	next *tiffOut
	off  int
}

// Output entry kinds. Raw entries carry their value; the others are written
// from blob offsets, blob lengths or child IFD offsets.
const (
	tiffOutRaw = iota
	tiffOutBlobOff
	tiffOutBlobLen
	tiffOutChild
)

// tiffOutEnt is one entry of the output IFD.
type tiffOutEnt struct {
	tag, typ uint16
	count    uint64
	raw      []byte
	kind     int
	blobs    []int
	kids     []*tiffOut
	extOff   int
}

// rebuild decides what each page keeps, lays the output out and writes it.
func (r *tiffRebuild) rebuild(top *tiffIFD) ([]byte, error) {
	r.blobIdx = map[[2]uint64]int{}
	var pages []*tiffIFD
	primary := false
	for n := top; n != nil; n = n.next {
		pages = append(pages, n)
		if !r.reduced(n) {
			primary = true
		}
	}
	var kept []*tiffIFD
	for _, n := range pages {
		if primary && r.reduced(n) {
			r.j.remove(KindThumbnail, n.where+" reduced-resolution image", 1)
			continue
		}
		kept = append(kept, n)
	}
	if !primary {
		r.j.keep(KindStructure, "reduced-resolution pages (the file has no full-size page)", len(pages))
	}
	var heads []*tiffOut
	for i, n := range kept {
		out, err := r.buildIFD(n, primary)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			heads[i-1].next = out
		}
		heads = append(heads, out)
	}
	if len(heads) == 0 {
		return nil, fmt.Errorf("%w: no image to keep", ErrMalformed)
	}
	return r.write(heads[0])
}

// reduced reports whether a page is a reduced-resolution image: a thumbnail or
// preview of another image in the file.
func (r *tiffRebuild) reduced(n *tiffIFD) bool {
	p := &tiffParser{bo: r.bo, big: r.big}
	return p.first(n, tiffTagNewSubfileType, 0)&1 == 1
}

// buildIFD decides what one page keeps. Its SubIFD chains are built too, and a
// reduced-resolution SubIFD is dropped when the file has a full-size page.
func (r *tiffRebuild) buildIFD(n *tiffIFD, primary bool) (*tiffOut, error) {
	out := &tiffOut{}
	r.ifds = append(r.ifds, out)
	ents := append([]tiffRaw(nil), n.ents...)
	sort.SliceStable(ents, func(i, j int) bool { return ents[i].tag < ents[j].tag })
	compression := r.compression(n)
	if compression == 6 {
		return nil, fmt.Errorf("%w: old-style JPEG in TIFF (compression 6) is not cleaned", ErrUnsupported)
	}
	hasTiles := false
	for _, e := range ents {
		if e.tag == tiffTagTileOffsets {
			hasTiles = true
		}
	}
	sawOrientation := false
	for _, e := range ents {
		switch {
		case e.tag == tiffTagStripOffsets || e.tag == tiffTagStripCounts ||
			e.tag == tiffTagTileOffsets || e.tag == tiffTagTileCounts:
			continue
		case e.tag == tiffTagSubIFDs:
			if out2, err := r.subIFDs(n, e, primary); err != nil {
				return nil, err
			} else if out2 != nil {
				out.ents = append(out.ents, *out2)
			}
			continue
		case e.tag == tiffTagICC:
			r.icc(out, e)
			continue
		case e.tag == tiffTagOrientation:
			if !sawOrientation {
				r.j.keep(KindOrientation, n.where+" orientation", 1)
				sawOrientation = true
			}
			out.ents = append(out.ents, rawOut(e))
			continue
		case e.tag == tiffTagJPEGTables:
			// The tables of a JPEG-in-TIFF file are a JPEG stream without a scan.
			// They are cleaned as JPEG; the strips that use them are cleaned too.
			if compression != 7 {
				r.dropTag(n, e)
				continue
			}
			cleaned, err := cleanJPEGTables(r.j, e.val)
			if err != nil {
				return nil, err
			}
			out.ents = append(out.ents, tiffOutEnt{tag: e.tag, typ: 7, count: uint64(len(cleaned)), raw: cleaned, kind: tiffOutRaw})
			continue
		case e.tag == tiffTagExifIFD || e.tag == tiffTagGPSIFD || e.tag == tiffTagInterop:
			continue // reported with the private IFD below
		case r.dng && r.dngEntry(n, e, out):
			continue
		case tiffKeepTags[e.tag]:
			out.ents = append(out.ents, rawOut(e))
			continue
		}
		r.dropTag(n, e)
	}
	r.privateIFDs(n)
	if err := r.imageData(n, out, compression, hasTiles); err != nil {
		return nil, err
	}
	sort.SliceStable(out.ents, func(i, j int) bool { return out.ents[i].tag < out.ents[j].tag })
	return out, nil
}

// privateIFDs reports the Exif, GPS and interoperability entries of a page. The
// whole IFDs are dropped; each entry is counted under its kind.
func (r *tiffRebuild) privateIFDs(n *tiffIFD) {
	for _, pv := range n.priv {
		for _, e := range pv.ents {
			kind := exifTagKind(e.tag)
			if pv.name != "" && strings.Contains(pv.name, "GPS") {
				kind = KindGPS
			}
			r.j.remove(kind, pv.name, 1)
		}
	}
}

// compression returns the compression code of a page (1 when absent).
func (r *tiffRebuild) compression(n *tiffIFD) uint64 {
	return (&tiffParser{bo: r.bo, big: r.big}).first(n, tiffTagCompression, 1)
}

// dropTag reports one dropped tag of a page.
func (r *tiffRebuild) dropTag(n *tiffIFD, e tiffRaw) {
	if d, ok := tiffDropKinds[e.tag]; ok {
		r.j.remove(d.kind, n.where+" "+d.name, 1)
		return
	}
	r.j.remove(KindUnknownBlock, fmt.Sprintf("%s unknown or private tag %d", n.where, e.tag), 1)
}

// rawOut copies an entry unchanged. Values keep the file's byte order.
func rawOut(e tiffRaw) tiffOutEnt {
	return tiffOutEnt{tag: e.tag, typ: e.typ, count: e.count, raw: e.val, kind: tiffOutRaw}
}

// icc keeps an embedded colour profile under the existing profile rules, or
// drops it when the options ask for that.
func (r *tiffRebuild) icc(out *tiffOut, e tiffRaw) {
	if r.j.opts.DropColorProfile {
		r.j.remove(KindColorProfile, "ICC profile", 1)
		return
	}
	scrubbed, ok := scrubICC(r.j, e.val)
	if !ok {
		r.j.remove(KindColorProfile, "ICC profile that cannot be parsed", 1)
		return
	}
	r.j.keep(KindColorProfile, "ICC profile", 1)
	out.ents = append(out.ents, tiffOutEnt{tag: e.tag, typ: 7, count: uint64(len(scrubbed)), raw: scrubbed, kind: tiffOutRaw})
}

// subIFDs keeps the SubIFD chains that survive. A chain that is reduced-
// resolution is dropped when the file has a full-size page.
func (r *tiffRebuild) subIFDs(n *tiffIFD, e tiffRaw, primary bool) (*tiffOutEnt, error) {
	var kids []*tiffOut
	for _, sub := range n.subs {
		for s := sub; s != nil; s = s.next {
			if primary && r.reduced(s) {
				r.j.remove(KindThumbnail, s.where+" reduced-resolution image", 1)
				continue
			}
			out, err := r.buildIFD(s, primary)
			if err != nil {
				return nil, err
			}
			kids = append(kids, out)
		}
	}
	if len(kids) == 0 {
		return nil, nil
	}
	return &tiffOutEnt{tag: tiffTagSubIFDs, kind: tiffOutChild, kids: kids, count: uint64(len(kids))}, nil
}

// imageData writes the strip or tile entries of a page: the referenced data
// only, once per range, uncompressed strips cut to the bytes their rows need,
// and new-style JPEG strips cleaned as JPEG.
func (r *tiffRebuild) imageData(n *tiffIFD, out *tiffOut, compression uint64, tiled bool) error {
	p := &tiffParser{bo: r.bo, big: r.big}
	offs, counts, err := p.stripRefs(n)
	if err != nil {
		return err
	}
	if len(offs) == 0 {
		return fmt.Errorf("%w: %s has no image data", ErrMalformed, n.where)
	}
	geom := r.geometry(n, tiled)
	var offIdx, cntIdx []int
	for i := range offs {
		size := counts[i]
		if compression == 1 && geom.ok {
			if want, ok := geom.stripBytes(i, len(offs)); ok && size > want {
				r.j.remove(KindTrailing, n.where+" bytes after the image rows in a strip", int(size-want))
				size = want
			}
		}
		if idx, ok := r.blobIdx[[2]uint64{offs[i], size}]; ok {
			// Written already, for another strip or page that names the same bytes.
			offIdx = append(offIdx, idx)
			cntIdx = append(cntIdx, idx)
			continue
		}
		data := r.data[offs[i] : offs[i]+size]
		if compression == 7 {
			cleaned, err := cleanJPEG(r.j, data)
			if err != nil {
				return err
			}
			data = cleaned
		}
		idx, err := r.blob(offs[i], size, data)
		if err != nil {
			return err
		}
		offIdx = append(offIdx, idx)
		cntIdx = append(cntIdx, idx)
	}
	offTag, cntTag := uint16(tiffTagStripOffsets), uint16(tiffTagStripCounts)
	if tiled {
		offTag, cntTag = tiffTagTileOffsets, tiffTagTileCounts
	}
	out.ents = append(out.ents,
		tiffOutEnt{tag: offTag, kind: tiffOutBlobOff, blobs: offIdx, count: uint64(len(offIdx))},
		tiffOutEnt{tag: cntTag, kind: tiffOutBlobLen, blobs: cntIdx, count: uint64(len(cntIdx))},
	)
	r.j.keep(KindStructure, n.where+" image data copied unchanged", len(offs))
	return nil
}

// blob adds the output data for a range that is not written yet and returns its index. The
// data copied in total may not exceed the input size: a file that makes many
// overlapping references to its data would otherwise grow without bound.
func (r *tiffRebuild) blob(off, size uint64, data []byte) (int, error) {
	key := [2]uint64{off, size}
	r.copied += len(data)
	if r.copied > len(r.data) {
		return 0, fmt.Errorf("%w: image data is referenced more than once beyond the size of the file", ErrLimit)
	}
	r.blobs = append(r.blobs, tiffBlob{data: data})
	r.blobIdx[key] = len(r.blobs) - 1
	return len(r.blobs) - 1, nil
}

// tiffGeom is the picture geometry a strip size depends on.
type tiffGeom struct {
	w, h, spp, bps uint64
	planar         uint64
	rps            uint64
	tiled          bool
	tw, th         uint64
	ok             bool
}

// geometry reads the picture size, sample layout and strip size of a page. ok
// is false when a value is missing or too large to check, and then no strip is
// cut.
func (r *tiffRebuild) geometry(n *tiffIFD, tiled bool) tiffGeom {
	p := &tiffParser{bo: r.bo, big: r.big}
	g := tiffGeom{
		w:      p.first(n, tiffTagWidth, 0),
		h:      p.first(n, tiffTagLength, 0),
		spp:    p.first(n, tiffTagSamples, 1),
		planar: p.first(n, tiffTagPlanar, 1),
		tiled:  tiled,
		tw:     p.first(n, tiffTagTileWidth, 0),
		th:     p.first(n, tiffTagTileLength, 0),
	}
	g.rps = p.first(n, tiffTagRowsPerStrip, g.h)
	g.bps = 0
	if e, ok := n.get(tiffTagBitsPerSample); ok {
		for _, v := range p.uints(e) {
			if v > g.bps {
				g.bps = v
			}
		}
	}
	if g.bps == 0 {
		g.bps = 1
	}
	g.ok = g.w > 0 && g.h > 0 && g.spp > 0 && g.spp <= 1<<16 && g.bps <= 64 &&
		g.w <= 1<<32 && g.h <= 1<<32 && g.rps > 0
	if tiled {
		g.ok = g.ok && g.tw > 0 && g.th > 0
	}
	return g
}

// rowBytes is the bytes of one row of width samples, rounded up to whole bytes.
// ok is false when the product is too large to be a real row.
func (g tiffGeom) rowBytes(width uint64) (uint64, bool) {
	bits := width * g.bps
	if g.planar != 2 {
		bits *= g.spp
	}
	if bits > 1<<50 {
		return 0, false
	}
	return (bits + 7) / 8, true
}

// stripBytes is the number of bytes strip i needs: its rows of decoded samples.
// Tiles always need a full tile. ok is false when the strip index does not fit
// the picture.
func (g tiffGeom) stripBytes(i, count int) (uint64, bool) {
	if g.tiled {
		rb, ok := g.rowBytes(g.tw)
		if !ok || !g.ok {
			return 0, false
		}
		return mulCheck(rb, g.th)
	}
	perPlane := (g.h + g.rps - 1) / g.rps
	r := uint64(i)
	if g.planar == 2 {
		r = uint64(i) % perPlane
	}
	if r >= perPlane {
		return 0, false
	}
	rows := g.rps
	if rest := g.h - r*g.rps; rest < rows {
		rows = rest
	}
	rb, ok := g.rowBytes(g.w)
	if !ok {
		return 0, false
	}
	return mulCheck(rb, rows)
}

// mulCheck multiplies two sizes and refuses an overflow.
func mulCheck(a, b uint64) (uint64, bool) {
	if a != 0 && b > (1<<62)/a {
		return 0, false
	}
	return a * b, true
}

// offType returns the entry type and element size of offsets in the output.
func (r *tiffRebuild) offType() (uint16, int) {
	if r.big {
		return 16, 8
	}
	return 4, 4
}

// write lays out the output IFDs, their external values and the image data, and
// writes the file. Offsets are fixed by the layout before any value is written.
func (r *tiffRebuild) write(head *tiffOut) ([]byte, error) {
	cs, es, os := 2, 12, 4
	if r.big {
		cs, es, os = 8, 20, 8
	}
	hdr := 8
	if r.big {
		hdr = 16
	}
	cursor := hdr
	for _, ifd := range r.ifds {
		ifd.off = cursor
		cursor += cs + len(ifd.ents)*es + os
		for i := range ifd.ents {
			e := &ifd.ents[i]
			if n := r.valueLen(e); n > os {
				e.extOff = cursor
				cursor += n + n%2
			}
		}
	}
	for i := range r.blobs {
		r.blobs[i].off = cursor
		cursor += len(r.blobs[i].data) + len(r.blobs[i].data)%2
	}
	if !r.big && uint64(cursor) > 1<<32-1 {
		return nil, fmt.Errorf("%w: cleaned TIFF needs more than 4 GiB as classic TIFF", ErrLimit)
	}
	out := make([]byte, cursor)
	mark := []byte("II")
	if r.bo == binary.BigEndian {
		mark = []byte("MM")
	}
	copy(out, mark)
	if r.big {
		r.bo.PutUint16(out[2:], 43)
		r.bo.PutUint16(out[4:], 8)
		r.bo.PutUint16(out[6:], 0)
		r.bo.PutUint64(out[8:], uint64(head.off))
	} else {
		r.bo.PutUint16(out[2:], 42)
		r.bo.PutUint32(out[4:], uint32(head.off))
	}
	for _, ifd := range r.ifds {
		r.writeIFD(out, ifd, cs, es, os)
	}
	for _, b := range r.blobs {
		copy(out[b.off:], b.data)
	}
	return out, nil
}

// valueLen is the size in bytes of an output entry's value.
func (r *tiffRebuild) valueLen(e *tiffOutEnt) int {
	_, osz := r.offType()
	switch e.kind {
	case tiffOutBlobOff, tiffOutBlobLen:
		return len(e.blobs) * osz
	case tiffOutChild:
		return len(e.kids) * osz
	}
	return len(e.raw)
}

// writeIFD writes one output IFD table, its external values are written at
// the offsets the layout gave them.
func (r *tiffRebuild) writeIFD(out []byte, ifd *tiffOut, cs, es, os int) {
	p := ifd.off
	if r.big {
		r.bo.PutUint64(out[p:], uint64(len(ifd.ents)))
	} else {
		r.bo.PutUint16(out[p:], uint16(len(ifd.ents)))
	}
	p += cs
	typ, osz := r.offType()
	for i := range ifd.ents {
		e := &ifd.ents[i]
		entTyp := e.typ
		count := e.count
		switch e.kind {
		case tiffOutBlobOff, tiffOutBlobLen:
			entTyp, count = typ, uint64(len(e.blobs))
		case tiffOutChild:
			entTyp, count = 13, uint64(len(e.kids))
			if r.big {
				entTyp = 18
			}
		}
		r.bo.PutUint16(out[p:], e.tag)
		r.bo.PutUint16(out[p+2:], entTyp)
		if r.big {
			r.bo.PutUint64(out[p+4:], count)
		} else {
			r.bo.PutUint32(out[p+4:], uint32(count))
		}
		fp := p + 8
		if r.big {
			fp = p + 12
		}
		field := out[fp : fp+os]
		n := r.valueLen(e)
		if n <= os {
			r.putValue(field, e, osz)
		} else {
			if r.big {
				r.bo.PutUint64(field, uint64(e.extOff))
			} else {
				r.bo.PutUint32(field, uint32(e.extOff))
			}
			r.putValue(out[e.extOff:e.extOff+n], e, osz)
		}
		p += es
	}
	if ifd.next != nil {
		if r.big {
			r.bo.PutUint64(out[p:], uint64(ifd.next.off))
		} else {
			r.bo.PutUint32(out[p:], uint32(ifd.next.off))
		}
	}
}

// putValue writes the value of an entry into dst.
func (r *tiffRebuild) putValue(dst []byte, e *tiffOutEnt, osz int) {
	switch e.kind {
	case tiffOutBlobOff:
		for i, b := range e.blobs {
			r.putOff(dst[i*osz:], uint64(r.blobs[b].off), osz)
		}
	case tiffOutBlobLen:
		for i, b := range e.blobs {
			r.putOff(dst[i*osz:], uint64(len(r.blobs[b].data)), osz)
		}
	case tiffOutChild:
		for i, k := range e.kids {
			r.putOff(dst[i*osz:], uint64(k.off), osz)
		}
	default:
		copy(dst, e.raw)
	}
}

// putOff writes one offset of size osz.
func (r *tiffRebuild) putOff(dst []byte, v uint64, osz int) {
	if osz == 8 {
		r.bo.PutUint64(dst, v)
	} else {
		r.bo.PutUint32(dst, uint32(v))
	}
}
