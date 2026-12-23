package clean

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"testing"
)

// pfChunk makes one PNG chunk with its length and CRC.
func pfChunk(typ string, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	out = append(out, typ...)
	out = append(out, body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

// pfZlib compresses b as zlib, the form IDAT, iCCP and compressed text use.
func pfZlib(b []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

// pfSeeds covers every chunk branch in cleanPNG: IHDR, IDAT and fdAT, IEND,
// eXIf with and without orientation and a second eXIf, iCCP (valid, bad and
// with DropColorProfile), the text chunks with planted text, tIME, dSIG, the
// kept colour and animation chunks, pHYs, an unknown ancillary chunk, an
// unknown critical chunk, and bytes after IEND.
func pfSeeds() [][]byte {
	sig := []byte("\x89PNG\r\n\x1a\n")
	ihdr := pfChunk("IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0})
	idat := pfChunk("IDAT", pfZlib([]byte{0, 1, 2, 3}))
	iend := pfChunk("IEND", nil)
	file := func(parts ...[]byte) []byte {
		out := append([]byte{}, sig...)
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	exif6 := pfChunk("eXIf", jfExif(6)[6:])
	exif1 := pfChunk("eXIf", jfExif(1)[6:])
	profile := testICC("CANARY-PNG-ICC")
	iccp := pfChunk("iCCP", append([]byte("icc\x00\x00"), pfZlib(profile)...))
	bad := pfChunk("iCCP", []byte("bad\x00\x00\x01\x02"))
	text := pfChunk("tEXt", []byte("Comment\x00CANARY-PNG-TEXT"))
	xmp := pfChunk("iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00<x>CANARY-PNG-XMP</x>"))
	ztxt := pfChunk("zTXt", append([]byte("Software\x00\x00"), pfZlib([]byte("CANARY-PNG-SOFT"))...))
	keep := []byte{}
	for _, c := range []struct {
		typ  string
		body []byte
	}{
		{"gAMA", []byte{0, 0, 0xB1, 0x8F}},
		{"cHRM", make([]byte, 32)},
		{"sRGB", []byte{0}},
		{"sBIT", []byte{8, 8, 8}},
		{"pHYs", make([]byte, 9)},
		{"cICP", []byte{1, 13, 0, 1}},
		{"mDCv", make([]byte, 24)},
		{"cLLi", make([]byte, 8)},
		{"bKGD", []byte{0, 0, 0, 0, 0, 0}},
		{"hIST", []byte{0, 1}},
		{"tRNS", []byte{0, 0, 0, 0, 0, 0}},
	} {
		keep = append(keep, pfChunk(c.typ, c.body)...)
	}
	return [][]byte{
		file(ihdr, idat, iend),
		file(ihdr, keep, idat, iend),
		file(ihdr, exif6, idat, iend),
		file(ihdr, exif1, exif6, idat, iend),
		file(ihdr, iccp, idat, iend),
		file(ihdr, bad, idat, iend),
		file(ihdr, text, xmp, ztxt, idat, iend),
		file(ihdr, pfChunk("tIME", []byte{7, 0xE4, 1, 1, 0, 0, 0}), pfChunk("dSIG", []byte("sig")), idat, iend),
		file(ihdr, pfChunk("acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0}), pfChunk("fcTL", make([]byte, 26)), idat, pfChunk("fdAT", []byte{0, 0, 0, 1, 1, 2}), iend),
		file(ihdr, pfChunk("vpAg", []byte("CANARY-PNG-VPAG")), idat, iend),
		file(ihdr, pfChunk("XYZW", []byte("x")), idat, iend),
		append(file(ihdr, idat, iend), []byte("CANARY-PNG-TAIL")...),
	}
}

func FuzzPNG(f *testing.F) {
	for _, s := range pfSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatPNG)
		checkCanary(t, data, "CANARY-PNG")
	})
}

func TestFuzzPNGSeedsAccepted(t *testing.T) {
	coreSeedsAccepted(t, pfSeeds()[:10], FormatPNG)
}
