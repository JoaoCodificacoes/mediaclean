package clean

import (
	"bytes"
	"encoding/binary"
)

// cr3Canaries are planted text values that must be gone from a cleaned CR3.
var cr3Canaries = []string{
	"ARTISTCANARY", "COPYCANARY", "DATECANARY", "DTORIGCANARY", "USERCANARY",
	"FWCANARY", "OWNERCANARY", "AFCANARY", "GPSCANARY", "THUMBCANARY",
	"XMPCANARY", "PRVWEXIFCANARY", "TRACKEXIFCANARY", "TSCANARY",
}

// cr3Kept are planted values that must still be in a cleaned CR3: the make and
// model, a kept exposure rational, a kept maker-note setting, a colour record
// and the raw image data, which is never changed.
var cr3Kept = []string{"CANONCAM-MODEL", "KEEPCOLOR", "RAWPIXELCANARY"}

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

// cr3Field is one TIFF entry for a generated CMT block.
type cr3Field struct {
	tag   uint16
	typ   uint16
	count uint32
	value []byte // the value bytes; at most 4 bytes are stored inline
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
			count = uint32(len(f.value)) // byte-sized types: the count is the length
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

// cr3Sample is one track's sample: the bytes and the box layout around them.
type cr3Sample struct {
	format string
	data   []byte
}

// cr3Generate builds a synthetic Canon CR3 with the canaries planted in every
// metadata place: the CMT1-4 blocks, the THMB thumbnail, the XMP packet, the
// preview JPEG, the JPEG track, the CTMD records and the dates. Track 1 holds
// raw image bytes that must survive unchanged.
func cr3Generate() []byte {
	cmt1 := cr3TIFF([]cr3Field{
		{0x010f, 2, 6, []byte("Canon\x00")},
		{0x0110, 2, 16, []byte("CANONCAM-MODEL\x00")},
		{0x0132, 2, 20, []byte("2020:01:02 DATECANARY")},
		{0x013b, 2, 13, []byte("ARTISTCANARY\x00")},
		{0x8298, 2, 11, []byte("COPYCANARY\x00")},
	})
	cmt2 := cr3TIFF([]cr3Field{
		{0x829a, 5, 1, binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 1), 250)},
		{0x9003, 2, 20, []byte("2019:11:11 DTORIGCANARY")},
		{0x9286, 7, 16, []byte("USERCANARY-data\x00")},
	})
	cmt3 := cr3TIFF([]cr3Field{
		{0x0004, 3, 2, []byte{0x2a, 0, 0x2b, 0}},
		{0x0007, 2, 10, []byte("FWCANARY\x00\x00")},
		{0x0009, 2, 12, []byte("OWNERCANARY\x00")},
		{0x0010, 4, 1, []byte{0x01, 0x00, 0x00, 0x80}},
		{0x0026, 3, 4, []byte("AFCANARY")},
	})
	cmt4 := cr3TIFF([]cr3Field{
		{0x0000, 1, 4, []byte{2, 3, 0, 0}},
		{0x0002, 2, 10, []byte("GPSCANARY\x00")},
	})
	thmb := []byte("THUMBCANARY-jpeg-bytes")
	var blocks []byte
	blocks = append(blocks, cr3Mk("CMT1", cmt1)...)
	blocks = append(blocks, cr3Mk("CMT2", cmt2)...)
	blocks = append(blocks, cr3Mk("CMT3", cmt3)...)
	blocks = append(blocks, cr3Mk("CMT4", cmt4)...)
	blocks = append(blocks, cr3Mk("THMB", thmb)...)
	canon := cr3UUIDBox(cr3UUIDCMT, blocks)

	var ctmd []byte
	ctmd = append(ctmd, cr3CTMDRecord(1, []byte("TSCANARY-timing"))...)
	ctmd = append(ctmd, cr3CTMDRecord(0x01010007, []byte("KEEPCOLOR-wb"))...)
	ctmd = append(ctmd, cr3CTMDRecord(0x01010008, []byte("colour-record"))...)
	samples := []cr3Sample{
		{"CRAW", cr3JPEG("TRACKEXIFCANARY")},
		{"CRAW", []byte("\xff\x01\x00\x08RAWPIXELCANARY")},
		{"CRAW", []byte("\xff\x01\x00\x08rawdata-two")},
		{"CTMD", ctmd},
	}
	return cr3Assemble(samples, canon)
}

// cr3CTMDRecord returns one CTMD record: a 32-bit size, a 32-bit type and the payload.
func cr3CTMDRecord(typ uint32, payload []byte) []byte {
	out := binary.LittleEndian.AppendUint32(nil, uint32(8+len(payload)))
	out = binary.LittleEndian.AppendUint32(out, typ)
	return append(out, payload...)
}

// cr3Assemble lays out ftyp, moov, the XMP and preview uuid boxes, and mdat. It
// is built twice so the chunk offsets point at the real sample bytes.
func cr3Assemble(samples []cr3Sample, canon []byte) []byte {
	xmp := cr3UUIDBox(cr3UUIDXMP, []byte("<x:xmpmeta>XMPCANARY</x:xmpmeta>"))
	prvw := cr3UUIDBox(cr3UUIDPRVW, cr3JPEG("PRVWEXIFCANARY"))
	ftyp := cr3Mk("ftyp", []byte("crx \x00\x00\x00\x01crx "))
	offsets := make([]uint64, len(samples))
	// The moov length does not depend on the offsets, so one pass fixes them
	// and a second pass writes them.
	moov := cr3Mk("moov", cr3MoovBody(samples, canon, offsets))
	start := uint64(len(ftyp) + len(moov) + len(xmp) + len(prvw) + 8)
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
	return append(out, cr3Mk("mdat", mdatBody)...)
}

// cr3MoovBody builds the moov body: mvhd and four tracks, with dates set, and
// the Canon uuid box.
func cr3MoovBody(samples []cr3Sample, canon []byte, offsets []uint64) []byte {
	mvhd := cr3Mk("mvhd", cr3FullBox(cr3BE32(0x11111111), cr3BE32(0x22222222), make([]byte, 80)))
	out := append([]byte{}, mvhd...)
	for i, s := range samples {
		out = append(out, cr3TrackBox(i, s, offsets[i])...)
	}
	return append(out, canon...)
}

// cr3TrackBox builds one trak: tkhd, mdhd with dates, and the sample table with
// one sample of constant size.
func cr3TrackBox(i int, s cr3Sample, off uint64) []byte {
	tkhd := cr3Mk("tkhd", cr3FullBox(cr3BE32(0x33333333), cr3BE32(0x44444444), make([]byte, 76)))
	mdhd := cr3Mk("mdhd", cr3FullBox(cr3BE32(0x55555555), cr3BE32(0x66666666), make([]byte, 12)))
	entry := append(append(cr3BE32(8+16), []byte(s.format)...), make([]byte, 16)...)
	stsd := cr3Mk("stsd", cr3FullBox(cr3BE32(1), entry))
	stsz := cr3Mk("stsz", cr3FullBox(cr3BE32(uint32(len(s.data))), cr3BE32(1)))
	co64 := cr3Mk("co64", cr3FullBox(cr3BE32(1), cr3BE64(off)))
	stbl := cr3Mk("stbl", append(append(stsd, stsz...), co64...))
	minf := cr3Mk("minf", stbl)
	mdia := cr3Mk("mdia", append(mdhd, minf...))
	return cr3Mk("trak", append(tkhd, mdia...))
}

// cr3TIFFHasTag reports whether a TIFF block holds an IFD0 entry with the tag.
func cr3TIFFHasTag(block []byte, tag uint16) bool {
	if len(block) < 8 {
		return false
	}
	n := int(binary.LittleEndian.Uint16(block[8:]))
	for i := 0; i < n; i++ {
		p := 10 + 12*i
		if p+2 <= len(block) && binary.LittleEndian.Uint16(block[p:]) == tag {
			return true
		}
	}
	return false
}

// cr3Count counts the occurrences of a text in data.
func cr3Count(data []byte, text string) int {
	return bytes.Count(data, []byte(text))
}
