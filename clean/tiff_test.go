package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"math/rand"
	"strings"
	"testing"

	"golang.org/x/image/tiff"
)

// decodeTIFF is the independent oracle: the standard TIFF decoder of
// golang.org/x/image. It decodes the first page of a classic TIFF.
func decodeTIFF(data []byte) (image.Image, error) {
	return tiff.Decode(bytes.NewReader(data))
}

// decodeFirst decodes the first page with the oracle and fails the test when
// the standard decoder rejects the file.
func decodeFirst(t testing.TB, data []byte) image.Image {
	t.Helper()
	img, err := decodeTIFF(data)
	if err != nil {
		t.Fatalf("standard decoder rejects a file: %v", err)
	}
	return img
}

// runTIFF runs Clean on a TIFF and fails the test on error.
func runTIFF(t *testing.T, data []byte, opts Options) Result {
	t.Helper()
	return mustClean(t, data, opts)
}

// variants are the four TIFF layouts: classic or BigTIFF, each in both byte
// orders.
var tiffVariants = []struct {
	name       string
	bigEndian  bool
	bigTIFF    bool
	classicLen bool
}{
	{"classic-LE", false, false, true},
	{"classic-BE", true, false, true},
	{"big-LE", false, true, false},
	{"big-BE", true, true, false},
}

// TestTIFFPixelsUnchanged cleans plain TIFFs in every variant and checks that the
// first page decodes to the same pixels. The oracle is x/image/tiff, which reads
// classic files only, so BigTIFF output is checked by the corpus gate instead.
func TestTIFFPixelsUnchanged(t *testing.T) {
	for _, v := range tiffVariants {
		t.Run(v.name, func(t *testing.T) {
			src := tifGray(v.bigEndian, v.bigTIFF, 37, 23)
			res := runTIFF(t, src, Options{})
			if res.Format != FormatTIFF {
				t.Fatalf("format = %q, want TIFF", res.Format)
			}
			if !v.classicLen {
				return
			}
			want := decodeFirst(t, src)
			got := decodeFirst(t, res.Data)
			if !samePixels(want, got) {
				t.Fatalf("pixels changed by cleaning")
			}
		})
	}
}

// TestTIFFPixelsUnchangedLayouts covers tiled, deflate-compressed and RGB
// images. Compressed data is copied, so the decoder must see the same bytes.
func TestTIFFPixelsUnchangedLayouts(t *testing.T) {
	const w, h = 40, 33
	pix3 := tifPixels(w, h, 3)
	cases := map[string]tifSpec{
		"rgb-strips": {pages: []tifPage{{w: w, h: h, spp: 3, bps: 8, compression: 1,
			blobs: tifStrips(pix3, w, h, 3, 5), rps: 5}}},
		"deflate": {pages: []tifPage{{w: w, h: h, spp: 3, bps: 8, compression: 8,
			blobs: [][]byte{tifZlib(pix3)}, rps: h}}},
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			src := tifFile(spec)
			res := runTIFF(t, src, Options{})
			if !samePixels(decodeFirst(t, src), decodeFirst(t, res.Data)) {
				t.Fatalf("pixels changed by cleaning")
			}
		})
	}
}

// TestTIFFTiledPixelsUnchanged checks tiles. Each tile is a full tile size, so
// the decoder reads the same bytes after cleaning.
func TestTIFFTiledPixelsUnchanged(t *testing.T) {
	const tw, th = 16, 16
	const w, h = 32, 32
	pix := tifPixels(w, h, 1)
	var tiles [][]byte
	for ty := 0; ty < h; ty += th {
		for tx := 0; tx < w; tx += tw {
			tile := make([]byte, 0, tw*th)
			for y := 0; y < th; y++ {
				tile = append(tile, pix[(ty+y)*w+tx:(ty+y)*w+tx+tw]...)
			}
			tiles = append(tiles, tile)
		}
	}
	src := tifFile(tifSpec{pages: []tifPage{{w: w, h: h, spp: 1, bps: 8, compression: 1,
		tiled: true, tw: tw, th: th, blobs: tiles}}})
	res := runTIFF(t, src, Options{})
	if !samePixels(decodeFirst(t, src), decodeFirst(t, res.Data)) {
		t.Fatalf("tiled pixels changed by cleaning")
	}
}

// TestTIFFHiddenDataRemoved plants the canary in every place a TIFF holds data
// (tags of every kind, Exif, GPS and interoperability IFDs, an unreferenced
// prefix and gap, slack in the last strip and bytes after the data) and checks
// that it is gone from the output and that the report names the removals.
func TestTIFFHiddenDataRemoved(t *testing.T) {
	for _, v := range tiffVariants {
		t.Run(v.name, func(t *testing.T) {
			src := hiddenTIFF(v.bigEndian, v.bigTIFF)
			if !bytes.Contains(src, []byte(canary)) {
				t.Fatal("test file does not carry the canary")
			}
			res := runTIFF(t, src, Options{})
			if bytes.Contains(res.Data, []byte(canary)) {
				t.Fatalf("canary survived cleaning")
			}
			for _, k := range []Kind{KindGPS, KindDevice, KindAuthor, KindDates, KindSoftware,
				KindComment, KindXMP, KindIPTC, KindTrailing, KindUserData} {
				if _, ok := findKind(res.Report.Removed, k); !ok {
					t.Errorf("no removed finding of kind %q", k)
				}
			}
			// The Exif and GPS IFDs are dropped whole; the report must say so.
			for _, where := range []string{"Exif IFD", "GPS IFD"} {
				if !reportLocates(res.Report.Removed, where) {
					t.Errorf("no removed finding names the %s", where)
				}
			}
			if v.classicLen {
				if !samePixels(decodeFirst(t, hiddenBaseline(v.bigEndian)), decodeFirst(t, res.Data)) {
					t.Fatalf("pixels changed by cleaning")
				}
			}
		})
	}
}

// reportLocates reports whether a removed finding names a location.
func reportLocates(list []Finding, text string) bool {
	for _, f := range list {
		if strings.Contains(f.Location, text) {
			return true
		}
	}
	return false
}

// hiddenTIFF builds a one-page grey image with the canary in every place.
func hiddenTIFF(bigEndian, bigTIFF bool) []byte {
	return buildHidden(bigEndian, bigTIFF, true)
}

// hiddenBaseline is the same image without any hidden data, for the pixel check.
func hiddenBaseline(bigEndian bool) []byte {
	return buildHidden(bigEndian, false, false)
}

// buildHidden builds the image. With hide false it has no canary at all.
func buildHidden(bigEndian, bigTIFF, hide bool) []byte {
	const w, h = 24, 19
	enc := tifEncoder(bigEndian, bigTIFF)
	pix := tifPixels(w, h, 1)
	strips := tifStrips(pix, w, h, 1, 6)
	var extra []tifEnt
	var children []tifChildSpec
	var prefix, gap, trailing []byte
	var slack []byte
	if hide {
		extra = hiddenTags()
		extra = append(extra, tifBytes(33550, 12, []byte("pixel scale "+canary)))
		extra = append(extra, tifBytes(33922, 12, []byte("tiepoint "+canary)))
		extra = append(extra, tifBytes(34735, 3, []byte("geokeys")))
		children = []tifChildSpec{
			{tag: 34665, ents: []tifEnt{ // Exif
				tifASCII(36867, "2001:01:01 00:00:00 "+canary), // DateTimeOriginal
				tifBytes(37510, 7, []byte("ascii\x00\x00\x00"+canary)),
				tifASCII(271, "exif make "+canary),
				tifASCII(42036, "exif lens "+canary),
			}},
			{tag: 34853, ents: []tifEnt{ // GPS
				tifASCII(1, "N"),
				tifBytes(27, 7, []byte("gps method "+canary)),
				tifASCII(29, "2001:01:01 "+canary),
			}},
		}
		prefix = []byte("unreferenced " + canary + "\x00\x00")
		gap = []byte("gap " + canary + "\x00\x00")
		trailing = []byte("after the data " + canary)
		slack = []byte("slack " + canary + strings.Repeat("S", 40))
	}
	_ = enc
	first := tifPage{
		w: w, h: h, spp: 1, bps: 8, compression: 1,
		blobs: strips, rps: 6, slack: slack,
		extra:    []tifEnt{enc.short(274, 1)},
		children: children,
	}
	if hide {
		first.extra = append(first.extra, extra...)
	}
	return tifFile(tifSpec{bigEndian: bigEndian, bigTIFF: bigTIFF,
		pages: []tifPage{first}, prefix: prefix, gap: gap, trailing: trailing})
}

// TestTIFFCameraRawRefused checks that TIFF-based camera raw files are refused
// and never cleaned as a plain TIFF.
func TestTIFFCameraRawRefused(t *testing.T) {
	enc := tifEncoder(false, false)
	plain := func(prefix []byte, extra ...tifEnt) []byte {
		return tifFile(tifSpec{prefix: prefix, pages: []tifPage{{w: 8, h: 8, spp: 1, bps: 8, compression: 1,
			blobs: tifStrips(tifPixels(8, 8, 1), 8, 8, 1, 8), rps: 8, extra: extra}}})
	}
	// CR2 keeps "CR" and a version after the header, before the first IFD.
	cr2 := plain([]byte{'C', 'R', 2, 0, 0, 0, 0, 0}, enc.long(50706, 1))
	rw2 := plain(nil)
	rw2[2], rw2[3] = 0x55, 0 // Panasonic magic "IIU" instead of 42
	orf := plain(nil)
	copy(orf[0:4], "IIRO") // Olympus magic
	cases := map[string][]byte{
		"DNG (DNGVersion tag)": plain(nil, enc.long(50706, 0x01040000)),
		"CR2 signature":        cr2,
		"RW2 signature":        rw2,
		"ORF signature":        orf,
		"CFA pattern":          plain(nil, tifBytes(33422, 1, []byte{0, 1, 1, 2})),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Clean(context.Background(), data, Options{})
			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("err = %v, want ErrUnsupported", err)
			}
		})
	}
}

// TestTIFFOldJPEGRefused checks that old-style JPEG in TIFF (compression 6) is
// refused: its tables and scans are offsets that a rebuild cannot check.
func TestTIFFOldJPEGRefused(t *testing.T) {
	data := tifFile(tifSpec{pages: []tifPage{{w: 8, h: 8, spp: 1, bps: 8, compression: 6,
		blobs: [][]byte{make([]byte, 40)}, rps: 8}}})
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestTIFFReducedImageDropped checks that a reduced-resolution page (thumbnail)
// is dropped and reported when the file has a full-size page.
func TestTIFFReducedImageDropped(t *testing.T) {
	reduced := uint32(1)
	const w, h = 24, 24
	pix := tifPixels(w, h, 1)
	small := tifPixels(6, 6, 1)
	src := tifFile(tifSpec{pages: []tifPage{
		{w: w, h: h, spp: 1, bps: 8, compression: 1, blobs: tifStrips(pix, w, h, 1, h), rps: h,
			subs: []tifPage{{w: 6, h: 6, spp: 1, bps: 8, compression: 1, blobs: [][]byte{small}, rps: 6,
				newSubfileType: &reduced}}},
		{w: 6, h: 6, spp: 1, bps: 8, compression: 1, blobs: [][]byte{small}, rps: 6,
			newSubfileType: &reduced},
	}})
	res := runTIFF(t, src, Options{})
	if n := countKind(res.Report.Removed, KindThumbnail); n != 2 {
		t.Fatalf("removed thumbnails = %d, want 2 (one SubIFD, one page)", n)
	}
	if !samePixels(decodeFirst(t, src), decodeFirst(t, res.Data)) {
		t.Fatal("full-size page changed by cleaning")
	}
}

// TestTIFFSlackRemoved checks that bytes an uncompressed strip carries beyond
// the rows it needs are removed and counted.
func TestTIFFSlackRemoved(t *testing.T) {
	const w, h = 16, 16
	pix := tifPixels(w, h, 1)
	slack := bytes.Repeat([]byte(canary), 50) // 500 bytes
	src := tifFile(tifSpec{pages: []tifPage{{w: w, h: h, spp: 1, bps: 8, compression: 1,
		blobs: tifStrips(pix, w, h, 1, 8), rps: 8, slack: slack}}})
	res := runTIFF(t, src, Options{})
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("slack bytes survived cleaning")
	}
	var n int
	for _, f := range res.Report.Removed {
		if f.Kind == KindTrailing {
			n += f.Count
		}
	}
	if n != len(slack) {
		t.Fatalf("removed trailing bytes = %d, want %d", n, len(slack))
	}
	if !samePixels(decodeFirst(t, src), decodeFirst(t, res.Data)) {
		t.Fatal("pixels changed by cleaning")
	}
}

// TestTIFFOrientationAndProfileKept checks that orientation and an embedded
// ICC profile are kept, and that they are listed under Kept.
func TestTIFFOrientationAndProfileKept(t *testing.T) {
	enc := tifEncoder(false, false)
	profile := iccTestProfile()
	src := tifFile(tifSpec{pages: []tifPage{{w: 8, h: 8, spp: 1, bps: 8, compression: 1,
		blobs: tifStrips(tifPixels(8, 8, 1), 8, 8, 1, 8), rps: 8,
		extra: []tifEnt{enc.short(274, 6), tifBytes(34675, 7, profile)}}}})
	res := runTIFF(t, src, Options{})
	if _, ok := findKind(res.Report.Kept, KindOrientation); !ok {
		t.Error("orientation not listed under Kept")
	}
	if _, ok := findKind(res.Report.Kept, KindColorProfile); !ok {
		t.Error("colour profile not listed under Kept")
	}
	if bytes.Index(res.Data, []byte("wtpt")) < 0 {
		t.Error("colour profile tag table missing from output")
	}
	// The creation date sits in the twelve bytes before the "acsp" signature.
	at := bytes.Index(res.Data, []byte("acsp"))
	if at < 12 || !bytes.Equal(res.Data[at-12:at], make([]byte, 12)) {
		t.Error("profile creation date was not zeroed")
	}
	res2 := runTIFF(t, src, Options{DropColorProfile: true})
	if bytes.Contains(res2.Data, []byte("wtpt")) {
		t.Error("DropColorProfile kept the profile")
	}
}

// iccTestProfile returns a 152-byte ICC profile with one tag ('wtpt').
func iccTestProfile() []byte {
	p := make([]byte, 152)
	binary.BigEndian.PutUint32(p[0:4], 152)
	binary.BigEndian.PutUint16(p[24:26], 2026) // creation date, year
	binary.BigEndian.PutUint16(p[26:28], 12)
	binary.BigEndian.PutUint16(p[28:30], 23)
	copy(p[36:40], "acsp")
	binary.BigEndian.PutUint32(p[128:132], 1)
	copy(p[132:136], "wtpt")
	binary.BigEndian.PutUint32(p[136:140], 144)
	binary.BigEndian.PutUint32(p[140:144], 8)
	copy(p[144:152], "\x00\x00\x00\x00\x00\x00\x00\x00")
	return p
}

// TestTIFFGeoTIFFRemoved checks that GeoTIFF tags, which give the location of
// the picture, are removed and reported as GPS data.
func TestTIFFGeoTIFFRemoved(t *testing.T) {
	enc := tifEncoder(false, false)
	src := tifFile(tifSpec{pages: []tifPage{{w: 8, h: 8, spp: 1, bps: 8, compression: 1,
		blobs: tifStrips(tifPixels(8, 8, 1), 8, 8, 1, 8), rps: 8,
		extra: []tifEnt{
			tifBytes(33550, 12, make([]byte, 24)),
			tifBytes(33922, 12, make([]byte, 48)),
			tifASCII(34737, "Lat 51.5 Lon -0.1 "+canary),
			enc.short(34735, 1, 1, 0, 1, 1024, 0, 1, 1),
		}}}})
	res := runTIFF(t, src, Options{})
	if n := countKind(res.Report.Removed, KindGPS); n < 4 {
		t.Fatalf("removed GeoTIFF items = %d, want at least four", n)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("GeoTIFF text survived cleaning")
	}
}

// TestTIFFCompressedDataCopied checks that compressed strips are copied byte for
// byte and not decoded, so an unusual compression code still works.
func TestTIFFCompressedDataCopied(t *testing.T) {
	blob := []byte{0x80, 0x01, 0x02, 0x03, 0x99, 0xAA, 0xBB, 0xCC}
	src := tifFile(tifSpec{pages: []tifPage{{w: 1000, h: 1000, spp: 3, bps: 8,
		compression: 5, blobs: [][]byte{blob}, rps: 1000}}})
	res := runTIFF(t, src, Options{})
	if !bytes.Contains(res.Data, blob) {
		t.Fatal("compressed strip was not copied unchanged")
	}
}

// TestTIFFNoPixelLimit checks that a large declared image is not refused by a
// pixel count: nothing is decoded, so the default pixel limit does not apply.
func TestTIFFNoPixelLimit(t *testing.T) {
	src := tifFile(tifSpec{pages: []tifPage{{w: 60000, h: 60000, spp: 1, bps: 8,
		compression: 5, blobs: [][]byte{{1, 2, 3}}, rps: 60000}}})
	if _, err := Clean(context.Background(), src, Options{}); err != nil {
		t.Fatalf("Clean refused a 3.6 gigapixel declaration: %v", err)
	}
}

// TestTIFFChainLoopRefused checks that a page chain that returns to an earlier
// page is refused, not followed forever.
func TestTIFFChainLoopRefused(t *testing.T) {
	src := tifFile(tifSpec{loop: true, pages: []tifPage{
		{w: 4, h: 4, spp: 1, bps: 8, compression: 1, blobs: [][]byte{make([]byte, 16)}, rps: 4},
		{w: 4, h: 4, spp: 1, bps: 8, compression: 1, blobs: [][]byte{make([]byte, 16)}, rps: 4},
	}})
	_, err := Clean(context.Background(), src, Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestTIFFIdempotent checks that cleaning a cleaned file changes nothing.
func TestTIFFIdempotent(t *testing.T) {
	for _, v := range tiffVariants {
		t.Run(v.name, func(t *testing.T) {
			once := runTIFF(t, hiddenTIFF(v.bigEndian, v.bigTIFF), Options{})
			twice := runTIFF(t, once.Data, Options{})
			if !bytes.Equal(once.Data, twice.Data) {
				t.Fatal("second clean changed the file")
			}
			if len(twice.Report.Removed) != 0 {
				t.Fatalf("second report removes %d items: %+v", len(twice.Report.Removed), twice.Report.Removed)
			}
		})
	}
}

// TestTIFFTruncatedAndCorruptRefused cuts the file at many lengths and flips
// bytes at seeded positions. Every call must return a typed error or a result,
// never panic.
func TestTIFFTruncatedAndCorruptRefused(t *testing.T) {
	src := hiddenTIFF(false, false)
	check := func(data []byte) {
		t.Helper()
		_, err := Clean(context.Background(), data, Options{})
		if err == nil {
			return
		}
		if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) &&
			!errors.Is(err, ErrLimit) && !errors.Is(err, ErrEncrypted) {
			t.Fatalf("untyped error: %v", err)
		}
	}
	for n := 0; n < len(src); n++ {
		check(src[:n])
	}
	rng := rand.New(rand.NewSource(7731))
	for i := 0; i < 2000; i++ {
		data := append([]byte(nil), src...)
		for k := 0; k < 1+rng.Intn(3); k++ {
			data[rng.Intn(len(data))] ^= byte(1 << uint(rng.Intn(8)))
		}
		check(data)
	}
}

// TestTIFFBuilderMakesDecodableFiles checks the test builder itself: its plain
// classic files must decode with the standard decoder, so the other tests
// compare real pixels.
func TestTIFFBuilderMakesDecodableFiles(t *testing.T) {
	img := decodeFirst(t, tifGray(false, false, 37, 23))
	if img.Bounds().Dx() != 37 || img.Bounds().Dy() != 23 {
		t.Fatalf("decoded size %v", img.Bounds())
	}
	if !samePixels(img, decodeFirst(t, tifGray(true, false, 37, 23))) {
		t.Fatal("little- and big-endian files decode differently")
	}
	decodeFirst(t, buildHidden(false, false, true))
	decodeFirst(t, buildHidden(true, false, true))
}

// TestTIFFJPEGInTIFFCleaned checks new-style JPEG in TIFF (compression 7): the
// canary in an APP and a COM segment of a strip and in the JPEGTables stream is
// removed, and the strip still decodes to the same pixels.
func TestTIFFJPEGInTIFFCleaned(t *testing.T) {
	img := gradient(32, 32)
	var enc bytes.Buffer
	if err := jpeg.Encode(&enc, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	strip, tables := jpegWithSegments(t, enc.Bytes())
	src := tifFile(tifSpec{pages: []tifPage{{w: 32, h: 32, spp: 3, bps: 8, compression: 7,
		photometric: 2, blobs: [][]byte{strip}, rps: 32,
		extra: []tifEnt{tifBytes(347, 7, tables)}}}})
	res := runTIFF(t, src, Options{})
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary in a JPEG segment survived cleaning")
	}
	want, err := jpeg.Decode(bytes.NewReader(enc.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	// The cleaned strip is the only JPEG in the output that is a full image.
	var got image.Image
	for i := 0; i+1 < len(res.Data); i++ {
		if res.Data[i] != 0xFF || res.Data[i+1] != 0xD8 {
			continue
		}
		if m, err := jpeg.Decode(bytes.NewReader(res.Data[i:])); err == nil && m.Bounds().Dx() == 32 {
			got = m
			break
		}
	}
	if got == nil {
		t.Fatal("no decodable JPEG strip in the output")
	}
	if !samePixels(want, got) {
		t.Fatal("JPEG strip pixels changed by cleaning")
	}
}

// jpegWithSegments adds an APP1 and a COM segment carrying the canary to a JPEG
// stream, and returns it with a JPEGTables stream: the quantisation and Huffman
// tables of the original, with the same canary segments.
func jpegWithSegments(t *testing.T, data []byte) (strip, tables []byte) {
	t.Helper()
	app := append([]byte("Exif\x00\x00"), []byte(canary)...)
	com := []byte("comment " + canary)
	seg := func(marker byte, body []byte) []byte {
		n := len(body) + 2
		return append([]byte{0xFF, marker, byte(n >> 8), byte(n)}, body...)
	}
	strip = append([]byte{0xFF, 0xD8}, seg(0xE1, app)...)
	strip = append(strip, seg(0xFE, com)...)
	tables = append([]byte{0xFF, 0xD8}, seg(0xE1, app)...)
	pos := 2
	for pos+4 <= len(data) {
		marker := data[pos+1]
		n := int(data[pos+2])<<8 | int(data[pos+3])
		segment := data[pos : pos+2+n]
		switch marker {
		case 0xD8:
		case 0xDB, 0xC4:
			tables = append(tables, segment...)
			strip = append(strip, segment...)
		case 0xDA:
			strip = append(strip, data[pos:]...)
			tables = append(tables, 0xFF, 0xD9)
			return strip, tables
		default:
			strip = append(strip, segment...)
		}
		pos += 2 + n
	}
	t.Fatal("JPEG has no scan")
	return nil, nil
}

// TestTIFFOverlappingStripsBounded checks that a file whose strips all point at
// the same small range cannot make the output larger than the input allows:
// every distinct range is copied once, and the total copied is capped by the
// input size. Compression 5 keeps the byte counts as written, so the
// references are not cut to the rows they need.
func TestTIFFOverlappingStripsBounded(t *testing.T) {
	const n = 2000
	le := binary.LittleEndian
	// Layout: header (8), IFD0 at 8 with 9 entries, the offset array, the count
	// array, then n+64 bytes of data the strips point into.
	ifdAt := 8
	entries := 9
	offArr := ifdAt + 2 + entries*12 + 4
	cntArr := offArr + 4*n
	dataAt := cntArr + 4*n
	buf := make([]byte, dataAt+n+64)
	copy(buf, "II")
	le.PutUint16(buf[2:], 42)
	le.PutUint32(buf[4:], uint32(ifdAt))
	le.PutUint16(buf[ifdAt:], uint16(entries))
	type ent struct {
		tag, typ uint16
		count    uint32
		val      uint32
	}
	ents := []ent{
		{256, 4, 1, 1}, {257, 4, 1, n}, {258, 3, 1, 8}, {259, 3, 1, 5},
		{262, 3, 1, 1}, {273, 4, n, uint32(offArr)}, {277, 3, 1, 1},
		{278, 4, 1, 1}, {279, 4, n, uint32(cntArr)},
	}
	for i, e := range ents {
		at := ifdAt + 2 + i*12
		le.PutUint16(buf[at:], e.tag)
		le.PutUint16(buf[at+2:], e.typ)
		le.PutUint32(buf[at+4:], e.count)
		if e.typ == 3 {
			le.PutUint16(buf[at+8:], uint16(e.val))
		} else {
			le.PutUint32(buf[at+8:], e.val)
		}
	}
	for i := 0; i < n; i++ {
		le.PutUint32(buf[offArr+4*i:], uint32(dataAt))
		le.PutUint32(buf[cntArr+4*i:], uint32(i+1))
	}
	_, err := Clean(context.Background(), buf, Options{})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit: overlapping references were copied", err)
	}
}

// TestTIFFTrailingBytesReported appends bytes after the image data. They are
// not part of the file's structure: they must be removed and reported.
func TestTIFFTrailingBytesReported(t *testing.T) {
	junk := []byte(strings.Repeat("J", 37))
	pix := tifPixels(4, 4, 1)
	data := tifFile(tifSpec{pages: []tifPage{{
		w: 4, h: 4, spp: 1, bps: 8, compression: 1,
		blobs: tifStrips(pix, 4, 4, 1, 4), rps: 4,
	}}, trailing: junk})
	res := runTIFF(t, data, Options{})
	if bytes.Contains(res.Data, junk) {
		t.Fatal("trailing bytes survive cleaning")
	}
	n := 0
	for _, f := range res.Report.Removed {
		if f.Kind == KindTrailing {
			n += f.Count
		}
	}
	if n < len(junk) {
		t.Fatalf("trailing bytes reported as %d, want at least %d", n, len(junk))
	}
}

// TestTIFFOddValueSecondCleanRemovesNothing writes an external value of odd
// length, which the TIFF writer pads with one zero byte. A second clean must
// keep that pad byte and report nothing removed.
func TestTIFFOddValueSecondCleanRemovesNothing(t *testing.T) {
	for _, v := range tiffVariants {
		t.Run(v.name, func(t *testing.T) {
			pix := tifPixels(4, 4, 1)
			data := tifFile(tifSpec{bigEndian: v.bigEndian, bigTIFF: v.bigTIFF, pages: []tifPage{{
				w: 4, h: 4, spp: 1, bps: 8, compression: 1,
				blobs: tifStrips(pix, 4, 4, 1, 4), rps: 4,
				extra: []tifEnt{tifASCII(270, "abcdefgh")},
			}}})
			once := runTIFF(t, data, Options{})
			twice := runTIFF(t, once.Data, Options{})
			if !bytes.Equal(once.Data, twice.Data) {
				t.Fatal("second clean changed the file")
			}
			if len(twice.Report.Removed) != 0 {
				t.Fatalf("second report removes %d items: %+v", len(twice.Report.Removed), twice.Report.Removed)
			}
		})
	}
}

// TestTIFFOddStripSecondCleanRemovesNothing uses a compressed strip of odd
// length. The writer pads it with one zero byte; a second clean must not report
// that pad byte as unused.
func TestTIFFOddStripSecondCleanRemovesNothing(t *testing.T) {
	strip := []byte{0x6b, 0x60, 0x00, 0x11, 0x22}
	data := tifFile(tifSpec{pages: []tifPage{{
		w: 4, h: 4, spp: 1, bps: 8, compression: 32773,
		blobs: [][]byte{strip, strip}, rps: 2,
	}}})
	once := runTIFF(t, data, Options{})
	twice := runTIFF(t, once.Data, Options{})
	if !bytes.Equal(once.Data, twice.Data) {
		t.Fatal("second clean changed the file")
	}
	if len(twice.Report.Removed) != 0 {
		t.Fatalf("second report removes %d items: %+v", len(twice.Report.Removed), twice.Report.Removed)
	}
}

// TestTIFFCameraMakeAloneIsCleaned: a TIFF whose Make names a camera maker but
// that has no sensor data, DNG tag or raw magic is an ordinary TIFF. It is
// cleaned, not refused.
func TestTIFFCameraMakeAloneIsCleaned(t *testing.T) {
	for _, maker := range []string{"CANON", "NIKON CORPORATION", "SONY"} {
		t.Run(maker, func(t *testing.T) {
			data := tifFile(tifSpec{pages: []tifPage{{
				w: 4, h: 4, spp: 1, bps: 8, compression: 1, rps: 4,
				blobs: tifStrips(tifPixels(4, 4, 1), 4, 4, 1, 4),
				extra: []tifEnt{tifASCII(271, maker)},
			}}})
			mustClean(t, data, Options{})
		})
	}
}
