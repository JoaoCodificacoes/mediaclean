package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// Windows metafiles inside Office packages. A metafile is a list of drawing
// records. The records that draw text and shapes are kept as they are, because
// they are what a reader shows. The header description (free text naming the
// program and file) is cleared. EMF+ comments are kept, since they carry the
// drawing layer. Other comments with data are refused, because they can carry
// drawing records; empty ones are dropped. A bitmap record
// that embeds a JPEG or PNG stream is refused, since that stream can carry
// metadata this cleaner does not read.

const (
	emrHeader       = 1
	emrEOF          = 14
	emrComment      = 70
	emrHeaderBytes  = 88 // minimum EMF header size, with the description fields
	wmfPlaceable    = 0x9AC6CDD7
	wmfPlaceableLen = 22
	wmfEscape       = 0x0626
)

// emfImageRecords are the EMF record types that carry a bitmap.
var emfImageRecords = []uint32{76, 77, 78, 79, 80, 81, 114, 116, 117, 118}

// wmfImageRecords are the WMF function codes that carry a DIB bitmap.
var wmfImageRecords = []uint16{0x0940, 0x0B41, 0x0D33, 0x0F43, 0x0142, 0x0B23, 0x0F09}

// isEMF reports whether data starts with an EMF header.
func isEMF(data []byte) bool {
	return len(data) >= emrHeaderBytes && le32(data, 0) == emrHeader && le32(data, 40) == 0x464D4520
}

// isWMF reports whether data is a placeable WMF or a standard WMF header.
func isWMF(data []byte) bool {
	if len(data) >= wmfPlaceableLen && le32(data, 0) == wmfPlaceable {
		return true
	}
	return len(data) >= 18 && (le16(data, 0) == 1 || le16(data, 0) == 2) && le16(data, 2) == 9
}

// hasEmbeddedJPEGOrPNG reports whether a bitmap record holds a JPEG or PNG
// stream rather than raw pixels.
func hasEmbeddedJPEGOrPNG(rec []byte) bool {
	return bytes.Contains(rec, []byte{0xFF, 0xD8, 0xFF}) || bytes.Contains(rec, []byte("\x89PNG\r\n\x1a\n"))
}

// cleanEMF returns the EMF with the description cleared. EMF+ comments are kept;
// an empty comment is dropped; a comment with data is refused.
func cleanEMF(data []byte, t *ooxTally) ([]byte, error) {
	out := append([]byte(nil), data...)
	hsize := int(le32(out, 4))
	if hsize < emrHeaderBytes || hsize > len(out) {
		return nil, fmt.Errorf("%w: EMF header size", ErrMalformed)
	}
	if nd := le32(out, 60); nd > 0 {
		off := int(le32(out, 64))
		end := off + int(nd)*2
		if off < 88 || end > hsize || end < off {
			return nil, fmt.Errorf("%w: EMF description outside the header", ErrMalformed)
		}
		for i := off; i < end; i++ {
			out[i] = 0
		}
		binary.LittleEndian.PutUint32(out[60:], 0)
		binary.LittleEndian.PutUint32(out[64:], 0)
		t.add(true, KindProvenance, "EMF header description cleared", 1)
	}
	var b bytes.Buffer
	b.Write(out[:hsize])
	pos := hsize
	for pos < len(out) {
		if pos+8 > len(out) {
			return nil, fmt.Errorf("%w: EMF record past the end", ErrMalformed)
		}
		typ := le32(out, pos)
		size := int(le32(out, pos+4))
		if size < 8 || size%4 != 0 || pos+size > len(out) {
			return nil, fmt.Errorf("%w: EMF record size %d", ErrMalformed, size)
		}
		rec := out[pos : pos+size]
		pos += size
		switch {
		case typ == emrComment:
			if size >= 16 && string(rec[12:16]) == "EMF+" {
				b.Write(rec)
				t.add(false, KindStructure, "EMF+ comment records kept (drawing layer)", 1)
				break
			}
			if size >= 20 && string(rec[12:16]) == "GDIC" && le32(rec, 16) == gdicBeginGroup {
				// The group's description is a name. It is cleared; the group and
				// its rectangle are kept, so the drawing does not change.
				for i := 36; i < size; i++ {
					rec[i] = 0
				}
				b.Write(rec)
				t.add(true, KindStructure, "EMF group description cleared", 1)
				break
			}
			if size >= 20 && string(rec[12:16]) == "GDIC" && le32(rec, 16) == gdicEndGroup {
				b.Write(rec)
				break
			}
			// A comment with other data can hold drawing records (a GDIC comment
			// does, and dropping one changed the rendered text), so it is refused.
			if size > 12 {
				return nil, fmt.Errorf("%w: EMF comment record with data", ErrUnsupported)
			}
			t.add(true, KindUnknownBlock, "empty EMF comment record removed", 1)
		case containsUint32(emfImageRecords, typ) && hasEmbeddedJPEGOrPNG(rec):
			return nil, fmt.Errorf("%w: EMF bitmap record holds a JPEG or PNG stream", ErrUnsupported)
		default:
			b.Write(rec)
		}
		if typ == emrEOF {
			break
		}
	}
	res := b.Bytes()
	binary.LittleEndian.PutUint32(res[48:], uint32(len(res)))
	return res, nil
}

func containsUint32(list []uint32, v uint32) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// cleanWMF returns the WMF without its escape records and with a valid
// placeable checksum. An escape record is refused: dropping one changed the
// rendered text.
func cleanWMF(data []byte, t *ooxTally) ([]byte, error) {
	base := 0
	var out bytes.Buffer
	if le32(data, 0) == wmfPlaceable {
		if len(data) < wmfPlaceableLen {
			return nil, fmt.Errorf("%w: short placeable WMF header", ErrMalformed)
		}
		out.Write(data[:wmfPlaceableLen])
		base = wmfPlaceableLen
	}
	if len(data) < base+18 {
		return nil, fmt.Errorf("%w: short WMF header", ErrMalformed)
	}
	out.Write(data[base : base+18])
	pos := base + 18
	for pos < len(data) {
		if pos+6 > len(data) {
			return nil, fmt.Errorf("%w: WMF record past the end", ErrMalformed)
		}
		words := int(le32(data, pos))
		if words < 3 || pos+words*2 > len(data) {
			return nil, fmt.Errorf("%w: WMF record size %d", ErrMalformed, words)
		}
		rec := data[pos : pos+words*2]
		fn := le16(data, pos+4)
		pos += words * 2
		switch {
		case fn == 0: // end of metafile
			out.Write(rec)
			return finishWMF(out.Bytes(), base, t)
		case fn == wmfEscape:
			// Printer control escapes and the EMF copy in an MFCOMMENT escape are
			// dropped; any other escape carries drawing data and refuses the file.
			if note, ok := wmfEscapeKind(rec); ok {
				t.add(true, note.kind, note.text, 1)
				break
			}
			return nil, fmt.Errorf("%w: WMF escape record", ErrUnsupported)
		case containsUint16(wmfImageRecords, fn) && hasEmbeddedJPEGOrPNG(rec):
			return nil, fmt.Errorf("%w: WMF bitmap record holds a JPEG or PNG stream", ErrUnsupported)
		default:
			out.Write(rec)
		}
	}
	return finishWMF(out.Bytes(), base, t)
}

// finishWMF sets the header's size in words and the placeable checksum.
func finishWMF(res []byte, base int, t *ooxTally) ([]byte, error) {
	out := res
	hdr := base
	words := (len(out) - hdr) / 2
	binary.LittleEndian.PutUint32(out[hdr+4:], uint32(words))
	if base == wmfPlaceableLen {
		var sum uint16
		for i := 0; i < 10; i++ {
			sum ^= le16(out, i*2)
		}
		binary.LittleEndian.PutUint16(out[20:], sum)
	}
	return out, nil
}

func containsUint16(list []uint16, v uint16) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// GDI public comment identifiers and group comment types (MS-EMF).
const (
	gdicBeginGroup = 0x00000002
	gdicEndGroup   = 0x00000003
)

// wmfPrinterEscapes lists escape functions that only control a printer.
var wmfPrinterEscapes = []uint16{0x0001, 0x0002, 0x0008, 0x0011, 0x0012, 0x0013}

type wmfEscapeNote struct {
	kind Kind
	text string
}

// wmfEscapeKind reports whether a WMF escape record can be dropped without
// changing the drawing. The EMF copy in a WMFC MFCOMMENT escape is not in this
// list: the render changes without it (224041.docx, Symbol glyphs), so such a
// file is refused.
func wmfEscapeKind(rec []byte) (wmfEscapeNote, bool) {
	if len(rec) < 10 {
		return wmfEscapeNote{}, false
	}
	if containsUint16(wmfPrinterEscapes, le16(rec, 6)) {
		return wmfEscapeNote{KindDevice, "WMF printer escape removed"}, true
	}
	return wmfEscapeNote{}, false
}
