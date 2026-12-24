package clean

import (
	"bytes"
	"encoding/binary"
)

// cr3Canaries are planted text values that must be gone from a cleaned CR3.
// Each one sits in a place the cleaner must change: a dropped TIFF entry, a
// zeroed box, a preview or track JPEG segment, the dates, or a CTMD record that
// is not colour data.
var cr3Canaries = []string{
	"ARTISTCANARY", "COPYCANARY", "DATECANARY", "DTORIGCANARY", "USERCANARY",
	"FWCANARY", "OWNERCANARY", "AFCANARY", "GPSCANARY", "THUMBCANARY",
	"XMPCANARY", "PRVWEXIFCANARY", "TRACKEXIFCANARY", "TSCANARY",
	"COLOURDROPCANARY", "CNCVCANARY", "HDLRCANARY", "UNKNOWNBOXCANARY",
	"FREEBOXCANARY", "CDI1CANARY", "TAILCANARY", "GAPCANARY", "AFTEREOICANARY", "CTMDTAILCANARY",
	"UNKUUIDCANARY", "MOOVCANARY", "NESTEDCANARY", "TYPECANARY",
}

// cr3DateValues are the planted creation and modification times of mvhd, tkhd
// and mdhd. They must be zeroed in a cleaned CR3.
var cr3DateValues = [][]byte{
	{0x11, 0x11, 0x11, 0x11}, {0x22, 0x22, 0x22, 0x22},
	{0x33, 0x33, 0x33, 0x33}, {0x44, 0x44, 0x44, 0x44},
	{0x55, 0x55, 0x55, 0x55}, {0x66, 0x66, 0x66, 0x66},
}

// cr3Kept are planted values that must still be in a cleaned CR3: the model of
// the tested body, a colour value, and the raw image data.
var cr3Kept = []string{"Canon EOS M200", "KEEPCOLOR", "RAWPIXELCANARY"}

// cr3Mk returns one ISO-BMFF box: a size, a four-character type and a body.
func cr3Mk(typ string, body []byte) []byte {
	out := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(out, uint32(8+len(body)))
	copy(out[4:], typ)
	return append(out, body...)
}

// cr3UUIDBox returns a uuid box with the given 16-byte usertype (hex) and body.
func cr3UUIDBox(usertype string, body []byte) []byte {
	ut := make([]byte, 16)
	for i := range ut {
		ut[i] = hexByte(usertype[2*i : 2*i+2])
	}
	return cr3Mk("uuid", append(ut, body...))
}

func hexByte(s string) byte {
	var v byte
	for _, c := range []byte(s) {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= c - '0'
		case c >= 'a' && c <= 'f':
			v |= c - 'a' + 10
		}
	}
	return v
}

// cr3Field is one TIFF entry for a generated block. Byte-sized types take their
// count from the value length.
type cr3Field struct {
	tag   uint16
	typ   uint16
	count uint32
	value []byte
}

// cr3TIFF builds a little-endian TIFF block with one IFD0 of the given fields.
// Values longer than four bytes are stored after the IFD.
func cr3TIFF(fields []cr3Field) []byte {
	head := []byte{'I', 'I', 42, 0, 8, 0, 0, 0}
	ifdLen := 2 + 12*len(fields) + 4
	var ifd, tail []byte
	ifd = binary.LittleEndian.AppendUint16(ifd, uint16(len(fields)))
	for _, f := range fields {
		count := f.count
		if f.typ == 1 || f.typ == 2 || f.typ == 6 || f.typ == 7 {
			count = uint32(len(f.value))
		}
		ifd = binary.LittleEndian.AppendUint16(ifd, f.tag)
		ifd = binary.LittleEndian.AppendUint16(ifd, f.typ)
		ifd = binary.LittleEndian.AppendUint32(ifd, count)
		if len(f.value) <= 4 {
			v := make([]byte, 4)
			copy(v, f.value)
			ifd = append(ifd, v...)
			continue
		}
		off := uint32(8 + ifdLen + len(tail))
		ifd = binary.LittleEndian.AppendUint32(ifd, off)
		tail = append(tail, f.value...)
		if len(f.value)%2 == 1 {
			tail = append(tail, 0)
		}
	}
	ifd = binary.LittleEndian.AppendUint32(ifd, 0)
	return append(append(head, ifd...), tail...)
}

// cr3FullBox returns the body of a full box: version 0, flags 0, then fields.
func cr3FullBox(fields ...[]byte) []byte {
	out := make([]byte, 4)
	for _, f := range fields {
		out = append(out, f...)
	}
	return out
}

func cr3BE32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func cr3BE64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// cr3JPEG returns a small JPEG with a JFIF APP0, an APP1 carrying text, and an
// end marker.
func cr3JPEG(app1 string) []byte {
	jfif := []byte{0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0}
	payload := append([]byte("Exif\x00\x00"), app1...)
	seg := append([]byte{0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(2+len(payload)))...)
	seg = append(seg, payload...)
	out := append([]byte{0xff, 0xd8}, jfif...)
	out = append(out, seg...)
	return append(out, 0xff, 0xd9)
}

// cr3Sample is one track's sample: the bytes and the sample format.
type cr3Sample struct {
	format string
	data   []byte
}

// cr3Generate builds a synthetic Canon CR3 with canaries in every place the
// cleaner decides something. Track 1 and 2 hold raw bytes that must survive.
func cr3Generate() []byte { return cr3Build(nil) }

// cr3Build is cr3Generate with extra track samples appended after the four tested ones
// and records put before the metadata records.
func cr3Build(extra []cr3Sample, records ...[]byte) []byte {
	cmt1 := cr3TIFF([]cr3Field{
		{0x010f, 2, 0, []byte("Canon\x00")},
		{0x0110, 2, 0, []byte("Canon EOS M200\x00")},
		{0x0132, 2, 0, []byte("2020:01:02 DATECANARY\x00")},
		{0x013b, 2, 0, []byte("ARTISTCANARY\x00")},
		{0x8298, 2, 0, []byte("COPYCANARY\x00")},
		{0x0112, 3, 1, []byte{1, 0, 0, 0}},
	})
	cmt2 := cr3TIFF([]cr3Field{
		{0x829a, 5, 1, binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 1), 250)},
		{0x9003, 2, 0, []byte("2019:11:11 DTORIGCANARY\x00")},
		{0x9286, 7, 0, []byte("USERCANARY-data\x00")},
		{0x8830, 2, 0, []byte("TYPECANARY\x00")}, // tag 0x8830 is allowed only as type 3
	})
	cmt3 := cr3TIFF([]cr3Field{
		{0x0004, 3, 12, cr3ShotInfo()},
		{0x0007, 2, 0, []byte("FWCANARY\x00\x00")},
		{0x0009, 2, 0, []byte("OWNERCANARY\x00")},
		{0x0010, 4, 1, []byte{0x01, 0x00, 0x00, 0x80}},
		{0x0026, 3, 4, []byte("AFCANARY")},
	})
	cmt4 := cr3TIFF([]cr3Field{
		{0x0000, 1, 4, []byte{2, 3, 0, 0}},
		{0x0002, 2, 0, []byte("GPSCANARY\x00")},
	})
	thmb := []byte("THUMBCANARY-jpeg-bytes")
	var blocks []byte
	blocks = append(blocks, cr3Mk("CMT1", cmt1)...)
	blocks = append(blocks, cr3Mk("CMT2", cmt2)...)
	blocks = append(blocks, cr3Mk("CMT3", cmt3)...)
	blocks = append(blocks, cr3Mk("CMT4", cmt4)...)
	blocks = append(blocks, cr3Mk("THMB", thmb)...)
	blocks = append(blocks, cr3Mk("CNCV", []byte("CNCVCANARY"))...)
	blocks = append(blocks, cr3Mk("CCTP", cr3CCTP)...)
	blocks = append(blocks, cr3Mk("CTBO", cr3CTBOBody())...)
	blocks = append(blocks, cr3Mk("free", []byte("FREEBOXCANARY"))...)
	blocks = append(blocks, cr3Mk("XTRA", []byte("UNKNOWNBOXCANARY"))...)
	canon := cr3UUIDBox(cr3UUIDCMT, blocks)
	udta := cr3Mk("udta", []byte("MOOVCANARY"))
	canon = append(append([]byte{}, udta...), canon...)

	ctmd := bytes.Join(records, nil)
	ctmd = append(ctmd, cr3CTMDRecord(1, []byte("TSCANARY-timing"))...)
	nested := cr3TIFF([]cr3Field{
		{0x0001, 3, 2, []byte{1, 0, 2, 0}},
		{0x0009, 2, 0, []byte("NESTEDCANARY\x00")},
	})
	ctmd = append(ctmd, cr3CTMDColour(0x01010007, append(cr3TIFF([]cr3Field{
		{0x4005, 7, 0, []byte("KEEPCOLOR-wb")},
		{0x1234, 2, 0, []byte("COLOURDROPCANARY\x00")},
	}), nested...))...)
	ctmd = append(ctmd, cr3CTMDColour(0x01010008, cr3TIFF([]cr3Field{
		{0x4001, 3, 2, []byte{1, 0, 2, 0}},
	}))...)
	ctmd = append(ctmd, []byte("CTMDTAILCANARY")...)
	samples := append([]cr3Sample{
		{"CRAW", cr3JPEG("TRACKEXIFCANARY")},
		{"CRAW", []byte("\xff\x01\x00\x08RAWPIXELCANARY")},
		{"CRAW", []byte("\xff\x01\x00\x08rawdata-two")},
		{"CTMD", ctmd},
	}, extra...)
	return cr3Assemble(samples, canon)
}

// cr3CTMDRecord returns one CTMD record: a 32-bit size, a 32-bit type and the payload.
func cr3CTMDRecord(typ uint32, payload []byte) []byte {
	out := binary.LittleEndian.AppendUint32(nil, uint32(8+len(payload)))
	out = binary.LittleEndian.AppendUint32(out, typ)
	return append(out, payload...)
}

// cr3CTMDColour returns a colour record: the record header, a 12-byte prefix
// (the cleaner's layout: the TIFF block starts 12 bytes into the body) and the TIFF block.
func cr3CTMDColour(typ uint32, tiff []byte) []byte {
	prefix := []byte{0x00, 0x01, 0xff, 0xff, 0x1e, 0, 0, 0, 0x69, 0x87, 0, 0}
	return cr3CTMDRecord(typ, append(prefix, tiff...))
}

// cr3Assemble lays out ftyp, moov, the XMP and preview uuid boxes, mdat and a
// trailing free box with a canary. It is built twice so the chunk offsets
// point at the real sample bytes.
func cr3Assemble(samples []cr3Sample, canon []byte) []byte {
	xmp := cr3UUIDBox(cr3UUIDXMP, []byte("<x:xmpmeta>XMPCANARY</x:xmpmeta>"))
	prvw := cr3UUIDBox(cr3UUIDPRVW, append(append([]byte("PRVWHEADER"), cr3JPEG("PRVWEXIFCANARY")...), []byte("AFTEREOICANARY")...))
	unk := cr3UUIDBox("11223344556677889900aabbccddeeff", []byte("UNKUUIDCANARY"))
	ftyp := cr3Mk("ftyp", []byte("crx \x00\x00\x00\x01crx isom"))
	offsets := make([]uint64, len(samples))
	moov := cr3Mk("moov", cr3MoovBody(samples, canon, offsets))
	start := uint64(len(ftyp) + len(moov) + len(xmp) + len(prvw) + len(unk) + 8)
	var mdatBody []byte
	for i, s := range samples {
		offsets[i] = start + uint64(len(mdatBody))
		mdatBody = append(mdatBody, s.data...)
	}
	moov = cr3Mk("moov", cr3MoovBody(samples, canon, offsets))
	out := append([]byte{}, ftyp...)
	out = append(out, moov...)
	out = append(out, xmp...)
	out = append(out, prvw...)
	out = append(out, unk...)
	mdatBody = append(mdatBody, []byte("GAPCANARY")...)
	out = append(out, cr3Mk("mdat", mdatBody)...)
	return append(out, cr3Mk("free", []byte("TAILCANARY"))...)
}

// cr3MoovBody builds the moov body: mvhd, four tracks with dates set, and the
// Canon uuid box.
func cr3MoovBody(samples []cr3Sample, canon []byte, offsets []uint64) []byte {
	mv := append([]byte(nil), cr3MVHD...)
	copy(mv[4:12], append(cr3BE32(0x11111111), cr3BE32(0x22222222)...))
	mvhd := cr3Mk("mvhd", mv)
	out := append([]byte{}, mvhd...)
	for i, s := range samples {
		out = append(out, cr3TrackBox(i, s, offsets[i])...)
	}
	return append(out, canon...)
}

// cr3TrackBox builds one trak: tkhd and mdhd with dates, and the one-sample
// sample table.
func cr3TrackBox(i int, s cr3Sample, off uint64) []byte {
	tk := append([]byte(nil), cr3TKHD...)
	copy(tk[4:12], append(cr3BE32(0x33333333), cr3BE32(0x44444444)...))
	copy(tk[12:16], cr3BE32(uint32(i+1)))
	tkhd := cr3Mk("tkhd", tk)
	mdhd := cr3Mk("mdhd", cr3FullBox(cr3BE32(0x55555555), cr3BE32(0x66666666), make([]byte, 12)))
	entry := append(append(cr3BE32(8+16), []byte(s.format)...), make([]byte, 16)...)
	if s.format == "CRAW" {
		entry = cr3CRAWEntry()
	}
	stsd := cr3Mk("stsd", cr3FullBox(cr3BE32(1), entry))
	stts := cr3Mk("stts", cr3FullBox(cr3BE32(1), cr3BE32(1), cr3BE32(1)))
	stsc := cr3Mk("stsc", cr3FullBox(cr3BE32(1), cr3BE32(1), cr3BE32(1), cr3BE32(1)))
	stsz := cr3Mk("stsz", cr3FullBox(cr3BE32(uint32(len(s.data))), cr3BE32(1)))
	co64 := cr3Mk("co64", cr3FullBox(cr3BE32(1), cr3BE64(off)))
	stbl := cr3Mk("stbl", append(append(append(append(stsd, stts...), stsc...), stsz...), co64...))
	dinf := cr3Mk("dinf", cr3Mk("dref", cr3DREF))
	minf := cr3Mk("minf", append(append(cr3Mk("vmhd", cr3VMHD), dinf...), stbl...))
	handler := append(make([]byte, 8), []byte("vide")...)
	handler = append(handler, make([]byte, 12)...)
	hdlr := cr3Mk("hdlr", append(handler, []byte("HDLRCANARY\x00")...))
	mdia := cr3Mk("mdia", append(append(mdhd, hdlr...), minf...))
	return cr3Mk("trak", append(tkhd, mdia...))
}

// cr3Count counts the occurrences of a text in data.
func cr3Count(data []byte, text string) int {
	return bytes.Count(data, []byte(text))
}

// cr3CTBOBody builds the Canon offset table: five entries with their indexes and
// zero offsets and sizes, which the cleaner accepts.
func cr3CTBOBody() []byte {
	out := cr3BE32(5)
	for i := 1; i <= 5; i++ {
		out = append(out, cr3BE32(uint32(i))...)
		out = append(out, make([]byte, 16)...)
	}
	return out
}

// cr3CRAWEntry builds a raw sample entry in the tested layout: the shared visual
// header with a 1624x1080 size, the four-byte gap and one free child.
func cr3CRAWEntry() []byte {
	h := append([]byte(nil), cr3CRAWHeader...)
	copy(h[32:36], []byte{0x06, 0x58, 0x04, 0x38})
	child := cr3Mk("free", []byte("FREEBOXCANARY"))
	cdi := cr3Mk("CDI1", append(make([]byte, 8), []byte("CDI1CANARY")...))
	out := append(h, []byte{0x00, 0x01, 0x00, 0x01}...)
	out = append(out, cr3Mk("CMP1", cr3CMP1)...)
	out = append(out, cdi...)
	out = append(out, child...)
	copy(out[0:4], cr3BE32(uint32(len(out))))
	return out
}

// cr3ShotInfo is a 12-element ShotInfo array: the length, then values. Element 9
// (SequenceNumber) holds 0xbeef, which the cleaner must zero.
func cr3ShotInfo() []byte {
	v := make([]byte, 2*12)
	for i := 0; i < 12; i++ {
		v[2*i] = 0x2a
	}
	v[0] = 12
	v[2*9], v[2*9+1] = 0xef, 0xbe
	return v
}
