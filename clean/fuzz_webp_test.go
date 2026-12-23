package clean

import (
	"encoding/binary"
	"testing"
)

// wpChunk makes one RIFF chunk with its size and the pad byte for odd sizes.
func wpChunk(typ string, body []byte) []byte {
	out := append([]byte(typ), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

// wpFile wraps chunks in a RIFF WEBP container.
func wpFile(chunks ...[]byte) []byte {
	var body []byte
	for _, c := range chunks {
		body = append(body, c...)
	}
	out := []byte("RIFF")
	out = binary.LittleEndian.AppendUint32(out, uint32(4+len(body)))
	out = append(out, "WEBP"...)
	return append(out, body...)
}

// wpSeeds covers every chunk branch in cleanWebP and cleanANMF: VP8X flags,
// VP8 and VP8L image data, ALPH, ANIM, ANMF with its own image chunks, ICCP
// (valid and not), EXIF with and without the "Exif" prefix, XMP, and an unknown
// chunk. Text is planted in EXIF, XMP and the unknown chunk.
func wpSeeds() [][]byte {
	vp8x := wpChunk("VP8X", []byte{0x2C, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	vp8 := wpChunk("VP8 ", []byte{0x30, 0x01, 0x00, 0x9D, 0x01, 0x2A, 1, 0, 1, 0, 0, 0})
	vp8l := wpChunk("VP8L", []byte{0x2F, 0, 0, 0, 0, 0})
	alph := wpChunk("ALPH", []byte{0, 1, 2, 3})
	anim := wpChunk("ANIM", []byte{0, 0, 0, 0, 0, 0})
	anmf := wpChunk("ANMF", append(make([]byte, 16), append(vp8, alph...)...))
	anmfIccp := wpChunk("ANMF", append(make([]byte, 16), append(wpChunk("ICCP", []byte("CANARY-WEBP-ICC")), vp8l...)...))
	iccp := wpChunk("ICCP", testICC("CANARY-WEBP"))
	badIccp := wpChunk("ICCP", []byte("not a profile"))
	exif := wpChunk("EXIF", jfExif(6)[6:])
	exifPrefixed := wpChunk("EXIF", append([]byte("Exif\x00\x00"), jfExif(3)[6:]...))
	exifNoOrient := wpChunk("EXIF", []byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00CANARY-WEBP-EXIF"))
	xmp := wpChunk("XMP ", []byte("<x:xmpmeta>CANARY-WEBP-XMP</x:xmpmeta>"))
	unknown := wpChunk("XYZW", []byte("CANARY-WEBP-UNKNOWN"))
	return [][]byte{
		wpFile(vp8),
		wpFile(vp8x, vp8l),
		wpFile(vp8x, iccp, vp8, alph, exif, xmp, unknown),
		wpFile(vp8x, badIccp, vp8),
		wpFile(vp8x, anim, anmf, anmf),
		wpFile(vp8x, anim, anmfIccp),
		wpFile(vp8x, exifPrefixed, exifNoOrient, vp8),
		wpFile(vp8x, anim, wpChunk("ANMF", append(make([]byte, 16), wpChunk("XYZW", []byte("x"))...))),
	}
}

func FuzzWebP(f *testing.F) {
	for _, s := range wpSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatWebP)
		checkCanary(t, data, "CANARY-WEBP")
	})
}

func TestFuzzWebPSeedsAccepted(t *testing.T) {
	coreSeedsAccepted(t, wpSeeds(), FormatWebP)
}
