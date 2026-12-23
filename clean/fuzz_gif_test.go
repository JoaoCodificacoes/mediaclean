package clean

import "testing"

// gfSub makes GIF data sub-blocks for b followed by the zero terminator.
func gfSub(b ...[]byte) []byte {
	var out []byte
	for _, p := range b {
		out = append(out, byte(len(p)))
		out = append(out, p...)
	}
	return append(out, 0)
}

// gfApp makes an application extension with its 11-byte identifier.
func gfApp(id string, data ...[]byte) []byte {
	return append([]byte{0x21, 0xFF, 11}, append([]byte(id), gfSub(data...)...)...)
}

// gfSeeds covers every branch of cleanGIF and gifExtension: the trailer, the
// image descriptor with and without a local table, graphic control (0xF9),
// the Netscape loop, the animation extension, the ICC application extension,
// the XMP block, an unknown application, comments, plain text, and an unknown
// label. Text is planted so the canary check covers each text field.
func gfSeeds() [][]byte {
	header := []byte("GIF89a\x01\x00\x01\x00")
	gct := append([]byte{0x80, 0, 0}, make([]byte, 6)...) // 2 colours, global table
	img := []byte{0x2C, 0, 0, 0, 0, 1, 0, 1, 0, 0}
	lzw := gfSub([]byte{0x44, 0x01})
	trailer := []byte{0x3B}
	gce := []byte{0x21, 0xF9, 4, 0, 0, 0, 0, 0}
	netscape := gfApp("NETSCAPE2.0", []byte{1, 0, 0})
	animext := gfApp("ANIMEXTS1.0", []byte{2, 0, 0})
	icc := gfApp("ICCRGBG1012", []byte("CANARY-GIF-ICC"))
	xmp := gfApp("XMP DataXMP", []byte("<x:xmpmeta>CANARY-GIF-XMP</x:xmpmeta>"), []byte{0x01, 0xFF, 0xFE})
	unknownApp := gfApp("CANARY-APP1", []byte("CANARY-GIF-APP"))
	comment := append([]byte{0x21, 0xFE}, gfSub([]byte("CANARY-GIF-COMMENT"))...)
	plain := append([]byte{0x21, 0x01, 12}, append(make([]byte, 12), gfSub([]byte("CANARY-GIF-TEXT"))...)...)
	unknownLabel := append([]byte{0x21, 0x99}, gfSub([]byte("CANARY-GIF-UNKNOWN"))...)
	localTable := append([]byte{0x2C, 0, 0, 0, 0, 1, 0, 1, 0, 0x80}, make([]byte, 6)...)
	file := func(parts ...[]byte) []byte {
		out := append([]byte{}, header...)
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	return [][]byte{
		file(img[:0:0], []byte{0x00, 0, 0}, img, []byte{2}, lzw, trailer),
		file([]byte{0x80, 0, 0}, make([]byte, 6), img, []byte{2}, lzw, trailer),
		file(gct, gce, img, []byte{2}, lzw, trailer),
		file(gct, netscape, animext, gce, img, []byte{2}, lzw, trailer),
		file(gct, icc, img, []byte{2}, lzw, trailer),
		file(gct, xmp, img, []byte{2}, lzw, trailer),
		file(gct, unknownApp, comment, plain, unknownLabel, img, []byte{2}, lzw, trailer),
		file(gct, localTable, []byte{2}, lzw, trailer),
		append(file(gct, img, []byte{2}, lzw, trailer), []byte("CANARY-GIF-TAIL")...),
	}
}

func FuzzGIF(f *testing.F) {
	for _, s := range gfSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatGIF)
		checkCanary(t, data, "CANARY-GIF")
	})
}

func TestFuzzGIFSeedsAccepted(t *testing.T) {
	coreSeedsAccepted(t, gfSeeds(), FormatGIF)
}
