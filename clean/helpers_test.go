package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"testing"
)

// These helpers build small test files by hand. Expected values in the tests
// come from the file format rules or from a standard decoder (image/png,
// image/jpeg, image/gif), never from this package's own parser.

// gradient returns a w by h image with a distinct colour per pixel, so a
// changed pixel shows up in a decoded comparison.
func gradient(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x * 13), G: uint8(y * 17), B: uint8(x*y + 5), A: 255})
		}
	}
	return img
}

// mustClean runs Clean and fails the test on error.
func mustClean(t *testing.T, data []byte, opts Options) Result {
	t.Helper()
	res, err := Clean(context.Background(), data, opts)
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	return res
}

// findKind returns the removed or kept finding of a kind, and whether it exists.
func findKind(list []Finding, k Kind) (Finding, bool) {
	for _, f := range list {
		if f.Kind == k {
			return f, true
		}
	}
	return Finding{}, false
}

// tiffBlock builds a little-endian TIFF block whose IFD0 has an ASCII Make tag
// and a pointer to a GPS IFD holding a latitude reference. When orientation is
// nonzero, IFD0 also has an orientation tag.
func tiffBlock(orientation uint16) []byte {
	var b []byte
	b = append(b, 'I', 'I', 42, 0)
	b = binary.LittleEndian.AppendUint32(b, 8) // IFD0 at offset 8
	n := 2
	if orientation != 0 {
		n = 3
	}
	// IFD0: entry count, entries, next IFD offset (0).
	type entry struct {
		tag, typ uint16
		count    uint32
		val      uint32
	}
	ifd0 := []entry{
		{0x010F, 2, 4, binary.LittleEndian.Uint32([]byte("CAM\x00"))}, // Make, inline
	}
	if orientation != 0 {
		ifd0 = append(ifd0, entry{0x0112, 3, 1, uint32(orientation)})
	}
	gpsOff := uint32(8 + 2 + n*12 + 4)
	ifd0 = append(ifd0, entry{0x8825, 4, 1, gpsOff}) // GPS IFD pointer
	b = binary.LittleEndian.AppendUint16(b, uint16(len(ifd0)))
	for _, e := range ifd0 {
		b = binary.LittleEndian.AppendUint16(b, e.tag)
		b = binary.LittleEndian.AppendUint16(b, e.typ)
		b = binary.LittleEndian.AppendUint32(b, e.count)
		b = binary.LittleEndian.AppendUint32(b, e.val)
	}
	b = binary.LittleEndian.AppendUint32(b, 0)
	// GPS IFD: one entry, GPSLatitudeRef = "N".
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 0x0001)
	b = binary.LittleEndian.AppendUint16(b, 2)
	b = binary.LittleEndian.AppendUint32(b, 2)
	b = append(b, 'N', 0, 0, 0)
	b = binary.LittleEndian.AppendUint32(b, 0)
	return b
}

// jpegSegment builds an APP segment: marker, length, payload.
func jpegSegment(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{0xFF, marker, byte(n >> 8), byte(n)}, payload...)
}

// insertAfterSOI puts segments straight after the start-of-image marker.
func insertAfterSOI(jpeg []byte, segs ...[]byte) []byte {
	out := []byte{0xFF, 0xD8}
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, jpeg[2:]...)
}

// pngChunk builds a PNG chunk with its CRC.
func pngChunk(typ string, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	out = append(out, typ...)
	out = append(out, body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

// insertBeforeIEND puts chunks in front of the final IEND chunk of a PNG.
func insertBeforeIEND(png []byte, chunks ...[]byte) []byte {
	iend := bytes.LastIndex(png, []byte("IEND")) - 4
	out := append([]byte(nil), png[:iend]...)
	for _, c := range chunks {
		out = append(out, c...)
	}
	return append(out, png[iend:]...)
}

// gifComment builds a GIF comment extension with one sub-block.
func gifComment(text string) []byte {
	out := []byte{0x21, 0xFE, byte(len(text))}
	out = append(out, text...)
	return append(out, 0)
}

// wavChunk builds a RIFF chunk with padding to an even length.
func wavChunk(id string, body []byte) []byte {
	out := append([]byte(id), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}
