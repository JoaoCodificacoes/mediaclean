package clean

import (
	"encoding/binary"
	"testing"
)

// bfFile wraps a DIB in a BITMAPFILEHEADER with the pixel offset.
func bfFile(dib, pixels []byte) []byte {
	off := uint32(14 + len(dib))
	out := []byte("BM")
	out = binary.LittleEndian.AppendUint32(out, off+uint32(len(pixels)))
	out = append(out, 0, 0, 0, 0)
	out = binary.LittleEndian.AppendUint32(out, off)
	out = append(out, dib...)
	return append(out, pixels...)
}

// bfInfo makes a BITMAPINFOHEADER-style DIB of the given header size with the
// fields after the header size filled in from the arguments.
func bfInfo(hdr int, w, h int32, bpp uint16, comp uint32, clrUsed uint32) []byte {
	b := make([]byte, hdr)
	binary.LittleEndian.PutUint32(b[0:], uint32(hdr))
	binary.LittleEndian.PutUint32(b[4:], uint32(w))
	binary.LittleEndian.PutUint32(b[8:], uint32(h))
	binary.LittleEndian.PutUint16(b[12:], 1)
	binary.LittleEndian.PutUint16(b[14:], bpp)
	binary.LittleEndian.PutUint32(b[16:], comp)
	binary.LittleEndian.PutUint32(b[32:], clrUsed)
	return b
}

// bfSeeds covers cleanBMP: 24 bpp (BI_RGB), 8 bpp with a palette, 32 bpp with
// BI_BITFIELDS masks, a V4 header, V5 headers with an embedded profile and with
// a linked profile (a file path, which is refused without DropColorProfile),
// trailing bytes after the pixel rows, and a header that claims too many rows.
func bfSeeds() [][]byte {
	px24 := []byte{1, 2, 3, 0}
	v3 := bfInfo(40, 1, 1, 24, 0, 0)
	pal := make([]byte, 8)
	v5 := func(csType uint32, profOff, profSize uint32, profile []byte) []byte {
		h := bfInfo(124, 1, 1, 24, 0, 0)
		binary.LittleEndian.PutUint32(h[56:], csType)
		binary.LittleEndian.PutUint32(h[112:], profOff)
		binary.LittleEndian.PutUint32(h[116:], profSize)
		return append(h, profile...)
	}
	masks := []byte{0, 0, 0xFF, 0, 0, 0xFF, 0, 0, 0, 0, 0, 0}
	return [][]byte{
		bfFile(v3, px24),
		bfFile(bfInfo(40, 2, 1, 8, 0, 2), append(append([]byte{}, pal...), 0, 1, 0, 0)),
		bfFile(append(bfInfo(40, 1, 1, 32, 3, 0), masks...), []byte{1, 2, 3, 4}),
		bfFile(bfInfo(108, 1, 1, 24, 0, 0), append(make([]byte, 108-40), px24...)),
		bfFile(v5(0x73524742, 0, 0, nil), px24),
		bfFile(v5(0x4C494E4B, 124, 16, testICC("CANARY-BMP")[:16]), px24),
		bfFile(v5(0x4C494E4B, 124, 22, []byte("C:\\CANARY-BMP-LINK.icc")), px24),
		append(bfFile(v3, px24), []byte("CANARY-BMP-TAIL")...),
		bfFile(bfInfo(40, 1, 1000000, 24, 0, 0), px24),
	}
}

func FuzzBMP(f *testing.F) {
	for _, s := range bfSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatBMP)
		checkCanary(t, data, "CANARY-BMP")
	})
}

func TestFuzzBMPSeedsAccepted(t *testing.T) {
	// The linked-profile seed is refused by design; the others must be accepted.
	seeds := bfSeeds()
	coreSeedsAccepted(t, append(seeds[:5:5], seeds[7]), FormatBMP)
}
