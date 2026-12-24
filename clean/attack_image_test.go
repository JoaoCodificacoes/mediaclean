package clean

import (
	"bytes"
	"encoding/binary"
)

// le is shorthand for the little-endian append functions the builders use.
var le = binary.LittleEndian

// atkIFD builds a classic little-endian IFD: entries of tag, type, count, value.
func atkIFD(next uint32, ents ...[4]uint32) []byte {
	b := le.AppendUint16(nil, uint16(len(ents)))
	for _, e := range ents {
		b = le.AppendUint16(b, uint16(e[0]))
		b = le.AppendUint16(b, uint16(e[1]))
		b = le.AppendUint32(b, e[2])
		b = le.AppendUint32(b, e[3])
	}
	return le.AppendUint32(b, next)
}

func atkTIFFHeader(ifd uint32) []byte {
	return le.AppendUint32([]byte{'I', 'I', 42, 0}, ifd)
}

// atkPage is the entries of a page of w by h pixels with one strip.
func atkPage(w, h, off, size uint32) [][4]uint32 {
	return [][4]uint32{{256, 4, 1, w}, {257, 4, 1, h}, {258, 3, 1, 8}, {259, 3, 1, 5},
		{262, 3, 1, 1}, {273, 4, 1, off}, {277, 3, 1, 1}, {278, 4, 1, h}, {279, 4, 1, size}}
}

// tiffSharedValue: n kept tags that all point at the same 512 KiB value.
func tiffSharedValue(n int) []byte {
	const big = 512 << 10
	b := atkTIFFHeader(8 + big)
	b = append(b, make([]byte, big)...)
	ents := atkPage(8, 8, 8, 64)
	for range n {
		ents = append(ents, [4]uint32{301, 1, big, 8}) // TransferFunction
	}
	return append(b, atkIFD(0, ents...)...)
}

// tiffSharedStrips: n pages that all use the same table of n*4 strips.
func tiffSharedStrips(n int) []byte {
	strips := uint32(4 * n)
	table := bytes.Repeat(le.AppendUint32(nil, 8), int(strips))
	b := atkTIFFHeader(uint32(8 + 2*len(table)))
	b = append(b, table...)
	b = append(b, bytes.Repeat([]byte{1, 0, 0, 0}, int(strips))...)
	for i := range n {
		next := uint32(0)
		if i < n-1 {
			next = uint32(len(b) + 2 + 5*12 + 4)
		}
		b = append(b, atkIFD(next, [4]uint32{256, 4, 1, 8}, [4]uint32{257, 4, 1, 8}, [4]uint32{259, 3, 1, 5},
			[4]uint32{273, 4, strips, 8}, [4]uint32{279, 4, strips, 8 + 4*strips})...)
	}
	return b
}

// tiffOverlappingIFDs: n sub-IFDs in one run of entries. Each starts one entry after the
// one before it, and all end at the same place.
func tiffOverlappingIFDs(n int) []byte {
	b := atkTIFFHeader(0)
	for i := range n {
		b = le.AppendUint16(b, uint16(n-i)) // the count of this IFD, inside an entry of the ones before
		b = append(b, 0, 0x10, 1, 0, 0, 0, 0, 0, 0, 0)
	}
	b = append(b, make([]byte, 8)...)
	subs := uint32(len(b))
	for i := range n {
		b = le.AppendUint32(b, uint32(8+12*i))
	}
	le.PutUint32(b[4:], uint32(len(b)))
	ents := append(atkPage(8, 8, 8, 8), [4]uint32{330, 4, uint32(n), subs})
	return append(b, atkIFD(0, ents...)...)
}

// tiffManyPages: n small pages in a chain.
func tiffManyPages(n int) []byte {
	b := append(atkTIFFHeader(16), make([]byte, 8)...)
	for i := range n {
		next := uint32(len(b) + 2 + 9*12 + 4)
		if i == n-1 {
			next = 0
		}
		b = append(b, atkIFD(next, atkPage(4, 2, 8, 8)...)...)
	}
	return b
}

// tiffJPEGStrips: n strips that all name the same JPEG, so it is cleaned n times.
func tiffJPEGStrips(n int) []byte {
	pic := append([]byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 11, 8, 0, 8, 0, 8, 1, 1, 0x11, 0, 0xFF, 0xDA, 0, 8, 1, 1, 0, 0, 63, 0}, make([]byte, 1<<20)...)
	pic = append(pic, 0xFF, 0xD9)
	b := append(atkTIFFHeader(0), pic...)
	offs := uint32(len(b))
	b = append(b, bytes.Repeat(le.AppendUint32(nil, 8), n)...)
	cnts := uint32(len(b))
	b = append(b, bytes.Repeat(le.AppendUint32(nil, uint32(len(pic))), n)...)
	le.PutUint32(b[4:], uint32(len(b)))
	return append(b, atkIFD(0, [4]uint32{256, 4, 1, 8}, [4]uint32{257, 4, 1, 8}, [4]uint32{259, 3, 1, 7},
		[4]uint32{273, 4, uint32(n), offs}, [4]uint32{279, 4, uint32(n), cnts})...)
}

// tiffHugePicture: a page of 2^32-1 by 2^32-1 pixels with an eight-byte strip.
func tiffHugePicture(int) []byte {
	b := append(atkTIFFHeader(16), make([]byte, 8)...)
	return append(b, atkIFD(0, atkPage(0xFFFFFFFF, 0xFFFFFFFF, 8, 8)...)...)
}

// tiffHugeCounts: strip tables that claim 2^32-1 entries.
func tiffHugeCounts(int) []byte {
	b := append(atkTIFFHeader(16), make([]byte, 8)...)
	return append(b, atkIFD(0, [4]uint32{256, 4, 1, 8}, [4]uint32{257, 4, 1, 8},
		[4]uint32{273, 4, 0xFFFFFFFF, 8}, [4]uint32{279, 4, 0xFFFFFFFF, 8})...)
}

// tiffLoop: an IFD whose next pointer and SubIFD tag both point back at it.
func tiffLoop(int) []byte {
	b := append(atkTIFFHeader(16), make([]byte, 8)...)
	return append(b, atkIFD(16, append(atkPage(4, 2, 8, 8), [4]uint32{330, 4, 1, 16})...)...)
}

// tiffBigCounts: a BigTIFF with 64-bit counts and offsets near 2^64.
func tiffBigCounts(int) []byte {
	b := []byte{'I', 'I', 43, 0, 8, 0, 0, 0}
	b = le.AppendUint64(b, 16)
	b = le.AppendUint64(b, 2)
	for _, v := range [][3]uint64{{273, 1<<64 - 1, 1<<64 - 8}, {279, 1 << 61, 16}} {
		b = le.AppendUint16(b, uint16(v[0]))
		b = le.AppendUint16(b, 16)
		b = le.AppendUint64(b, v[1])
		b = le.AppendUint64(b, v[2])
	}
	return le.AppendUint64(b, 0)
}

// iccOverlap: a colour profile whose n tags each name nearly the whole profile, one
// byte apart. A cleaner that copies each block once writes n times the input.
func iccOverlap(n, size int) []byte {
	p := make([]byte, size)
	binary.BigEndian.PutUint32(p, uint32(size))
	copy(p[36:], "acsp")
	binary.BigEndian.PutUint32(p[128:], uint32(n))
	for i := range n {
		e := p[132+12*i:]
		copy(e, "A2B0")
		binary.BigEndian.PutUint32(e[4:], 132)
		binary.BigEndian.PutUint32(e[8:], uint32(size-132-i))
	}
	return p
}

func atkPNG(w, h uint32, chunks ...[]byte) []byte {
	b := append([]byte(nil), pngSignature...)
	ihdr := binary.BigEndian.AppendUint32(nil, w)
	ihdr = append(binary.BigEndian.AppendUint32(ihdr, h), 8, 0, 0, 0, 0)
	b = append(b, pngChunk("IHDR", ihdr)...)
	for _, c := range chunks {
		b = append(b, c...)
	}
	b = append(b, pngChunk("IDAT", zlibBytes(make([]byte, 16)))...)
	return append(b, pngChunk("IEND", nil)...)
}

// pngICCOverlap: the overlapping profile, compressed in one iCCP chunk.
func pngICCOverlap(n int) []byte {
	return atkPNG(8, 8, pngChunk("iCCP", append([]byte("p\x00\x00"), zlibBytes(iccOverlap(n, 8<<20))...)))
}

// pngManyProfiles: n iCCP chunks that each inflate to 16 MiB.
func pngManyProfiles(n int) []byte {
	p := make([]byte, 16<<20)
	binary.BigEndian.PutUint32(p, uint32(len(p)))
	c := pngChunk("iCCP", append([]byte("p\x00\x00"), zlibBytes(p)...))
	return atkPNG(8, 8, bytes.Repeat(c, n))
}

// pngTextBombs: n zTXt and iTXt chunks that each inflate to 16 MiB.
func pngTextBombs(n int) []byte {
	z := zlibBytes(make([]byte, 16<<20))
	c := append(pngChunk("zTXt", append([]byte("k\x00\x00"), z...)), pngChunk("iTXt", append([]byte("k\x00\x01\x00\x00\x00"), z...))...)
	return atkPNG(8, 8, bytes.Repeat(c, n))
}

// pngHugeSides: 2^32-1 pixels on each side; the product does not fit 64 bits signed.
func pngHugeSides(int) []byte { return atkPNG(0xFFFFFFFF, 0xFFFFFFFF) }

// pngManyChunks: n empty IDAT chunks.
func pngManyChunks(n int) []byte { return atkPNG(8, 8, bytes.Repeat(pngChunk("IDAT", nil), n)) }

func atkGIF(w, h uint16, blocks ...[]byte) []byte {
	b := le.AppendUint16([]byte("GIF89a"), w)
	b = append(le.AppendUint16(b, h), 0x80, 0, 0, 0, 0, 0, 255, 255, 255)
	for _, x := range blocks {
		b = append(b, x...)
	}
	return append(b, 0x3B)
}

func atkGIFFrame(w, h uint16, lzw []byte) []byte {
	b := []byte{0x2C, 0, 0, 0, 0}
	b = append(le.AppendUint16(le.AppendUint16(b, w), h), 0, 2)
	for len(lzw) > 0 {
		k := min(255, len(lzw))
		b = append(append(b, byte(k)), lzw[:k]...)
		lzw = lzw[k:]
	}
	return append(b, 0)
}

func gifManyFrames(n int) []byte {
	return atkGIF(1, 1, bytes.Repeat(atkGIFFrame(1, 1, []byte{0x44, 1}), n))
}

// gifHugeFrame: a one-pixel screen with a frame of 65535 by 65535 pixels.
func gifHugeFrame(int) []byte { return atkGIF(1, 1, atkGIFFrame(65535, 65535, []byte{0x44, 1})) }

func gifHugeScreen(int) []byte { return atkGIF(65535, 65535, atkGIFFrame(1, 1, []byte{0x44, 1})) }

func atkJPEG(w, h uint16, segs ...[]byte) []byte {
	b := []byte{0xFF, 0xD8}
	for _, s := range segs {
		b = append(b, s...)
	}
	sof := []byte{8}
	sof = binary.BigEndian.AppendUint16(sof, h)
	sof = binary.BigEndian.AppendUint16(sof, w)
	b = append(b, jpegSegment(0xC2, append(sof, 1, 1, 0x11, 0))...)
	b = append(b, jpegSegment(0xDA, []byte{1, 1, 0, 0, 63, 0})...)
	return append(b, 0, 0xFF, 0xD9)
}

// jpegManyScans: a progressive JPEG with n scans.
func jpegManyScans(n int) []byte {
	b := atkJPEG(16, 16)
	return append(append(b[:len(b)-2:len(b)-2], bytes.Repeat(append(jpegSegment(0xDA, []byte{1, 1, 0, 0, 63, 0}), 0), n)...), 0xFF, 0xD9)
}

func jpegManyMarkers(n int) []byte {
	return atkJPEG(16, 16, bytes.Repeat(jpegSegment(0xDD, []byte{0, 1}), n))
}

func jpegRestarts(n int) []byte {
	b := atkJPEG(16, 16)
	return append(append(b[:len(b)-2:len(b)-2], bytes.Repeat([]byte{0xFF, 0xD0}, n)...), 0xFF, 0xD9)
}

func jpegFill(n int) []byte {
	b := atkJPEG(16, 16)
	return append(append(b[:len(b)-2:len(b)-2], bytes.Repeat([]byte{0xFF}, n)...), 0xD9)
}

func jpegHugeFrame(int) []byte { return atkJPEG(65535, 65535) }

// jpegManyProfiles: n APP2 segments with an overlapping profile.
func jpegManyProfiles(n int) []byte {
	icc := append([]byte("ICC_PROFILE\x00\x01\x01"), iccOverlap(2700, 65000)...)
	return atkJPEG(16, 16, bytes.Repeat(jpegSegment(0xE2, icc), n))
}

// jpegExifLoop: n Exif blocks whose IFDs point at each other.
func jpegExifLoop(n int) []byte {
	t := atkTIFFHeader(8)
	ptr := [4]uint32{0x8769, 4, 1, 8}
	for range 400 {
		t = append(t, atkIFD(8, ptr)...)
	}
	return atkJPEG(16, 16, bytes.Repeat(jpegSegment(0xE1, append([]byte("Exif\x00\x00"), t...)), n))
}

func atkRIFF(form string, chunks ...[]byte) []byte { return riffContainer(form, chunks...) }

func webpManyChunks(n int) []byte {
	return atkRIFF("WEBP", riffPart("VP8 ", make([]byte, 16)), bytes.Repeat(riffPart("junk", nil), n))
}

func webpManyProfiles(n int) []byte {
	return atkRIFF("WEBP", riffPart("VP8 ", make([]byte, 16)), bytes.Repeat(riffPart("ICCP", iccOverlap(1000, 32<<10)), n))
}

// webpHuffman: a lossless picture whose code lengths build an oversized table, the
// shape of CVE-2023-4863. The cleaner copies picture data and must not decode it.
func webpHuffman(int) []byte {
	return atkRIFF("WEBP", riffPart("VP8L", append([]byte{0x2F, 0xFF, 0xFF, 0xFF, 0x0F}, bytes.Repeat([]byte{0xAA, 0x55}, 4096)...)))
}

func bmpHugeSides(int) []byte {
	d := bfInfo(40, -0x80000000, -0x80000000, 1, 0, 0)
	return bfFile(d, make([]byte, 64))
}

func pnmHugeSides(int) []byte { return []byte("P5\n2147483648 2147483648\n255\n0") }

func pnmManySpaces(n int) []byte { return append([]byte("P5"), bytes.Repeat([]byte(" "), n)...) }

// psdZipTail: a one-pixel merged image whose ZIP stream goes on for n MiB.
func psdZipTail(n int) []byte {
	b := append([]byte("8BPS\x00\x01"), make([]byte, 6)...)
	b = binary.BigEndian.AppendUint16(b, 1)
	b = binary.BigEndian.AppendUint32(b, 1)
	b = binary.BigEndian.AppendUint32(b, 1)
	b = binary.BigEndian.AppendUint16(b, 8)
	b = binary.BigEndian.AppendUint16(b, 1)
	b = append(b, make([]byte, 12)...)
	b = append(b, 0, 2)
	return append(b, atkZlibZeros(n<<20)...)
}

// psdDeepDescriptor: smart object descriptors nested n deep.
func psdDeepDescriptor(n int) []byte {
	d := psdDescriptor([]psdItem{{"warp", bytes.Repeat([]byte("Objc\x00\x00\x00\x00\x00\x00\x00\x04null\x00\x00\x00\x01\x00\x00\x00\x04warp"), n)}})
	return buildPSD(psdSpec{blocks: []psdBlock{{"SoLd", append([]byte("soLD\x00\x00\x00\x04"), d...)}}, merged: psdRawMerged()})
}

// cr2RepeatedJPEG: IFD0 of a CR2 with n entries that name the same JPEG.
func cr2RepeatedJPEG(n int) []byte {
	pic := append(cr2FakeJPEG(), make([]byte, 1<<20)...)
	b := append([]byte("II*\x00\x00\x00\x00\x00CR\x02\x00\x00\x00\x00\x00Canon\x00"), pic...)
	ents := [][4]uint32{{0x010F, 2, 6, 16}, {0x0202, 4, 1, uint32(len(pic))}}
	for range n {
		ents = append(ents, [4]uint32{0x0201, 4, 1, 22})
	}
	le.PutUint32(b[4:], uint32(len(b)))
	return append(b, atkIFD(0, ents...)...)
}

// cr2ManyEntries: a CR2 IFD with n kept entries.
func cr2ManyEntries(n int) []byte {
	b := []byte("II*\x00\x18\x00\x00\x00CR\x02\x00\x00\x00\x00\x00Canon\x00\x00\x00")
	ents := [][4]uint32{{0x010F, 2, 6, 16}}
	for range n {
		ents = append(ents, [4]uint32{0x0100, 4, 1, 1})
	}
	return append(b, atkIFD(0, ents...)...)
}

// cr3ManyBoxes: a CR3 with n empty boxes at the top level.
func cr3ManyBoxes(n int) []byte {
	return append(cr3Generate(), bytes.Repeat([]byte{0, 0, 0, 8, 'j', 'u', 'n', 'k'}, n)...)
}

// cr3ManyRecords: n metadata records, then a colour record of 8n bytes that is searched
// for TIFF headers.
func cr3ManyRecords(n int) []byte {
	var ctmd []byte
	for range n {
		ctmd = append(ctmd, cr3CTMDRecord(1, nil)...)
	}
	big := cr3TIFF(nil)
	ctmd = append(ctmd, cr3CTMDColour(0x01010007, append(big, make([]byte, 8*n)...))...)
	return cr3Build(nil, ctmd)
}

func jp2ManyBoxes(n int) []byte {
	return jpFile(bytes.Repeat(jpBox("junk"), n))
}

// j2kHugeTiles: a codestream of 2^32-1 pixels a side split in one-pixel tiles.
func j2kHugeTiles(n int) []byte {
	siz := binary.BigEndian.AppendUint16(nil, 0)
	for _, v := range []uint32{0xFFFFFFFF, 0xFFFFFFFF, 0, 0, 1, 1, 0, 0} {
		siz = binary.BigEndian.AppendUint32(siz, v)
	}
	siz = append(siz, 0, 1, 7, 1, 1)
	cs := append([]byte{0xFF, 0x4F}, j2kSeg(0xFF51, siz)...)
	cs = append(cs, j2kSeg(0xFF52, []byte{0, 0, 0, 1, 0, 0, 4, 4, 0, 0})...)
	cs = append(cs, j2kSeg(0xFF5C, []byte{0, 0})...)
	for i := range n {
		cs = append(cs, j2kTP(uint16(i), nil, []byte{0}, false)...)
	}
	return append(cs, 0xFF, 0xD9)
}

// jxlHugeSides: a naked codestream whose size header claims 2^30 pixels a side.
func jxlHugeSides(int) []byte {
	return append([]byte{0xFF, 0x0A}, bytes.Repeat([]byte{0xFE}, 64)...)
}

func jxlManyBoxes(n int) []byte {
	b := append([]byte(nil), jxlSignatureBox...)
	b = append(b, jpBox("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))...)
	return append(b, bytes.Repeat(jpBox("jxlp", []byte{0, 0, 0, 0}), n)...)
}

func imageAttacks() []attack {
	return []attack{
		{name: "tiff-shared-value", n: 2000, build: tiffSharedValue},
		{name: "tiff-shared-strips", n: 6000, build: tiffSharedStrips},
		{name: "tiff-overlapping-ifds", n: 20000, build: tiffOverlappingIFDs},
		{name: "tiff-many-pages", n: 20000, build: tiffManyPages},
		{name: "tiff-jpeg-strips", n: 20000, build: tiffJPEGStrips},
		{name: "tiff-huge-picture", build: tiffHugePicture},
		{name: "tiff-huge-counts", build: tiffHugeCounts, refuse: ErrMalformed},
		{name: "tiff-loop", build: tiffLoop, refuse: ErrMalformed},
		{name: "tiff-bigtiff-counts", build: tiffBigCounts, refuse: ErrMalformed},
		{name: "png-icc-overlap", n: 1000, build: pngICCOverlap},
		{name: "png-many-profiles", n: 300, build: pngManyProfiles},
		{name: "png-text-bombs", n: 50, build: pngTextBombs},
		{name: "png-huge-sides", build: pngHugeSides, refuse: ErrLimit},
		{name: "png-many-chunks", n: 90000, build: pngManyChunks},
		{name: "gif-many-frames", n: 90000, build: gifManyFrames},
		{name: "gif-huge-frame", build: gifHugeFrame, refuse: ErrLimit},
		{name: "gif-huge-screen", build: gifHugeScreen, refuse: ErrLimit},
		{name: "jpeg-many-scans", n: 40000, build: jpegManyScans},
		{name: "jpeg-many-markers", n: 90000, build: jpegManyMarkers},
		{name: "jpeg-restarts", n: 1 << 20, build: jpegRestarts},
		{name: "jpeg-fill-bytes", n: 1 << 20, build: jpegFill},
		{name: "jpeg-huge-frame", build: jpegHugeFrame, refuse: ErrLimit},
		{name: "jpeg-many-profiles", n: 50, build: jpegManyProfiles},
		{name: "jpeg-exif-loop", n: 200, build: jpegExifLoop},
		{name: "webp-many-chunks", n: 90000, build: webpManyChunks},
		{name: "webp-many-profiles", n: 60, build: webpManyProfiles},
		{name: "webp-huffman", build: webpHuffman},
		{name: "bmp-huge-sides", build: bmpHugeSides},
		{name: "pnm-huge-sides", build: pnmHugeSides, refuse: ErrLimit},
		{name: "pnm-many-spaces", n: 1 << 20, build: pnmManySpaces, refuse: ErrLimit},
		{name: "psd-zip-tail", n: 256, build: psdZipTail, refuse: ErrLimit},
		{name: "psd-deep-descriptor", n: 100000, build: psdDeepDescriptor},
		{name: "cr2-repeated-jpeg", n: 20000, build: cr2RepeatedJPEG},
		{name: "cr2-many-entries", n: 65000, build: cr2ManyEntries},
		{name: "cr3-many-boxes", n: 1 << 20, build: cr3ManyBoxes},
		{name: "cr3-many-records", n: 40000, build: cr3ManyRecords},
		{name: "jp2-many-boxes", n: 90000, build: jp2ManyBoxes},
		{name: "j2k-huge-tiles", n: 30000, build: j2kHugeTiles},
		{name: "jxl-huge-sides", build: jxlHugeSides},
		{name: "jxl-many-boxes", n: 90000, build: jxlManyBoxes},
	}
}
