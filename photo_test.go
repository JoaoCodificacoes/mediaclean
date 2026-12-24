package mediaclean

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
)

func TestPhotoJPEGWithEXIFGPSDropped(t *testing.T) {
	in := jpegWithExif(t, encodeJPEG(t, newPattern(64, 48)), exifSegment(0))
	if !bytes.Contains(in, []byte("GPS-SECRET")) {
		t.Fatal("fixture has no EXIF to remove")
	}
	res := mustProcess(t, KindPhoto, in)
	if bytes.Contains(res.Data, []byte("Exif")) || bytes.Contains(res.Data, []byte("GPS-SECRET")) {
		t.Fatal("stored file still has EXIF data")
	}
	if res.ContentType != "image/jpeg" || res.Width != 64 || res.Height != 48 {
		t.Fatalf("result %+v", res)
	}
}

// TestPhotoOrientationApplied uses orientation 6 (rotate 90 degrees clockwise):
// the stored 40x20 image must come out 20x40. The left half of the source is
// red, so it ends up in the top half of the output; the blue right half ends
// up at the bottom.
func TestPhotoOrientationApplied(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			c := color.NRGBA{255, 0, 0, 255}
			if x >= 20 {
				c = color.NRGBA{0, 0, 255, 255}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	in := jpegWithExif(t, encodeJPEG(t, src), exifSegment(6))
	res := mustProcess(t, KindPhoto, in)
	if res.Width != 20 || res.Height != 40 {
		t.Fatalf("size %dx%d, want 20x40", res.Width, res.Height)
	}
	out := decodeOut(t, res.Data)
	if r, _, b, _ := out.At(10, 5).RGBA(); !(r > 0xC000 && b < 0x4000) {
		t.Fatalf("top of output not red: r=%x b=%x", r, b)
	}
	if r, _, b, _ := out.At(10, 35).RGBA(); !(b > 0xC000 && r < 0x4000) {
		t.Fatalf("bottom of output not blue: r=%x b=%x", r, b)
	}
}

func TestPhotoMalformedEXIFIgnored(t *testing.T) {
	cases := [][]byte{
		nil,
		[]byte("Exif\x00\x00"),
		[]byte("Exif\x00\x00II\x2a\x00\xff\xff\xff\xff"),
		[]byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\xff\xff"),
		[]byte("Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x00\x00\x01\x00\x00\x00\x00"),
	}
	for i, seg := range cases {
		if o, ok := exifOrientation(seg); ok && o != 0 {
			t.Fatalf("case %d: orientation %d from malformed EXIF", i, o)
		}
	}
	// A JPEG whose APP1 length runs past the end must not panic.
	bad := []byte{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF, 'E'}
	if got := jpegOrientation(formatJPEG, bad); got != 1 {
		t.Fatalf("orientation %d, want 1", got)
	}
}

// TestPhotoHugeDimensionsRefusedFromHeader: a 1x1 PNG whose header claims
// 100000 x 100000 must be refused as too_many_pixels, and the pixel data is
// never decoded (decoding would fail with a different reason).
func TestPhotoHugeDimensionsRefusedFromHeader(t *testing.T) {
	wantRefused(t, KindPhoto, pngWithDims(t, 100000, 100000), ReasonTooManyPixels)
}

func TestPhotoSideAndPixelCaps(t *testing.T) {
	wantRefused(t, KindPhoto, pngWithDims(t, 4097, 1), ReasonTooManyPixels)
	wantRefused(t, KindPhoto, pngWithDims(t, 5000, 3000), ReasonTooManyPixels)
}

// TestPhotoAtPixelCapAccepted is the largest allowed photo: 4096 x 4096 is
// exactly 16,777,216 pixels. It is shrunk to 2048 x 2048.
func TestPhotoAtPixelCapAccepted(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a 16.7 MP PNG")
	}
	// The race detector makes this decode several times slower, so the time
	// budget is raised for this test: it checks the size rule, not speed.
	l := DefaultLimits()
	l.TimeBudget = 2 * time.Minute
	p, err := New(l)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 4096, 4096))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	res, err := p.Process(context.Background(), KindPhoto, buf.Bytes())
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	if res.Width != 2048 || res.Height != 2048 {
		t.Fatalf("size %dx%d, want 2048x2048", res.Width, res.Height)
	}
}

func TestPhotoLongSideShrunk(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, newPattern(3000, 1000)); err != nil {
		t.Fatal(err)
	}
	res := mustProcess(t, KindPhoto, buf.Bytes())
	if res.Width != 2048 || res.Height != 682 {
		t.Fatalf("size %dx%d, want 2048x682", res.Width, res.Height)
	}
}

func TestPhotoTransparencyFlattenedOnBlack(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 0xFF // white, but fully transparent: alpha is 0 below
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	res := mustProcess(t, KindPhoto, buf.Bytes())
	r, g, b, _ := decodeOut(t, res.Data).At(4, 4).RGBA()
	if r > 0x1000 || g > 0x1000 || b > 0x1000 {
		t.Fatalf("transparent pixel not black: %x %x %x", r, g, b)
	}
}

func TestPhotoSVGAsJPEGRefused(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	wantRefused(t, KindPhoto, svg, ReasonBadType)
}

func TestPhotoHTMLAsPNGRefused(t *testing.T) {
	wantRefused(t, KindPhoto, []byte("<!DOCTYPE html><html><body>x</body></html>"), ReasonBadType)
}

// TestPhotoPolyglotTailGone: a JPEG with a ZIP and HTML appended is accepted,
// but only as the re-encoded image; the appended bytes do not survive.
func TestPhotoPolyglotTailGone(t *testing.T) {
	in := encodeJPEG(t, newPattern(32, 32))
	in = append(in, []byte("PK\x03\x04 zip payload")...)
	in = append(in, []byte("<html><script>x()</script></html>")...)
	res := mustProcess(t, KindPhoto, in)
	if bytes.Contains(res.Data, []byte("PK\x03\x04")) || bytes.Contains(res.Data, []byte("<html")) {
		t.Fatal("appended data survived the re-encode")
	}
}

func TestPhotoOneByteOverCap(t *testing.T) {
	data := append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, int(DefaultLimits().PhotoBytes)-2)...)
	wantRefused(t, KindPhoto, data, ReasonTooLarge)
}

// TestPhotoTruncatedNeverPanics cuts a valid JPEG at every length. A cut is
// either refused as a *Error or, for the full length, accepted.
func TestPhotoTruncatedNeverPanics(t *testing.T) {
	full := encodeJPEG(t, newPattern(24, 16))
	for n := 0; n < len(full); n++ {
		_, err := run(context.Background(), DefaultLimits(), KindPhoto, full[:n])
		if _, ok := err.(*Error); !ok {
			t.Fatalf("length %d: err %v, want *Error", n, err)
		}
	}
}

func decodeOut(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := decodeImage(formatJPEG, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestOrientedPointCorners checks where the source's top-left corner lands for
// each EXIF orientation, on a 5 x 3 source (so swapped sizes are distinct).
func TestOrientedPointCorners(t *testing.T) {
	const w, h = 5, 3
	want := map[int][2]int{
		1: {0, 0},
		2: {w - 1, 0},
		3: {w - 1, h - 1},
		4: {0, h - 1},
		5: {0, 0},
		6: {h - 1, 0},
		7: {h - 1, w - 1},
		8: {0, w - 1},
	}
	for o, p := range want {
		x, y := orientedPoint(o, 0, 0, w, h)
		if x != p[0] || y != p[1] {
			t.Fatalf("orientation %d: top-left goes to (%d,%d), want (%d,%d)", o, x, y, p[0], p[1])
		}
	}
}

// TestPhotoDecodeMemoryLimit: these fit the pixel cap but their decoders would
// take several times the memory of an ordinary photo.
func TestPhotoDecodeMemoryLimit(t *testing.T) {
	deep := image.NewNRGBA64(image.Rect(0, 0, 4096, 4096))
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, deep); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, KindPhoto, buf.Bytes(), ReasonTooManyPixels)

	// A progressive frame header claiming 4096 x 4096, refused before the scan.
	progressive := []byte{0xFF, 0xD8, 0xFF, 0xC2, 0, 17, 8, 0x10, 0, 0x10, 0, 3,
		1, 0x11, 0, 2, 0x11, 0, 3, 0x11, 0, 0xFF, 0xDA, 0, 2}
	wantRefused(t, KindPhoto, progressive, ReasonTooManyPixels)
}
