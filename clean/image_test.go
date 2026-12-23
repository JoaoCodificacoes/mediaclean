package clean

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// decodeJPEG and friends decode with the standard library, the independent
// oracle for "the picture did not change".
func decodeJPEG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("standard decoder rejected output: %v", err)
	}
	return img
}

func encodeJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradient(24, 16), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestJPEGRemovesMetadataAndKeepsPixels(t *testing.T) {
	orig := encodeJPEG(t)
	exif := append([]byte("Exif\x00\x00"), tiffBlock(0)...)
	in := insertAfterSOI(orig,
		jpegSegment(0xE1, exif),
		jpegSegment(0xFE, []byte("comment with a name")),
	)
	res := mustClean(t, in, Options{})
	if res.Format != FormatJPEG {
		t.Fatalf("format = %q, want JPEG", res.Format)
	}
	if bytes.Contains(res.Data, []byte("CAM")) || bytes.Contains(res.Data, []byte("Exif")) {
		t.Fatal("output still holds the Exif block")
	}
	if bytes.Contains(res.Data, []byte("comment with a name")) {
		t.Fatal("output still holds the comment")
	}
	if _, ok := findKind(res.Report.Removed, KindGPS); !ok {
		t.Error("GPS pointer not reported as removed")
	}
	if _, ok := findKind(res.Report.Removed, KindDevice); !ok {
		t.Error("device make not reported as removed")
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Error("comment not reported as removed")
	}
	want := decodeJPEG(t, orig).(*image.YCbCr)
	got := decodeJPEG(t, res.Data).(*image.YCbCr)
	if !bytes.Equal(want.Y, got.Y) || !bytes.Equal(want.Cb, got.Cb) || !bytes.Equal(want.Cr, got.Cr) {
		t.Fatal("decoded pixels differ after cleaning")
	}
}

func TestJPEGKeepsNonNormalOrientation(t *testing.T) {
	exif := append([]byte("Exif\x00\x00"), tiffBlock(6)...)
	in := insertAfterSOI(encodeJPEG(t), jpegSegment(0xE1, exif))
	res := mustClean(t, in, Options{})
	if _, ok := findKind(res.Report.Kept, KindOrientation); !ok {
		t.Fatal("orientation 6 not reported as kept")
	}
	// The rebuilt orientation entry: tag 0x0112, SHORT, count 1, value 6.
	wantTag := []byte{0x12, 0x01, 0x03, 0x00, 0x01, 0x00, 0x00, 0x00, 0x06, 0x00}
	if !bytes.Contains(res.Data, wantTag) {
		t.Fatal("rebuilt Exif does not hold orientation 6")
	}
	if bytes.Contains(res.Data, []byte("CAM")) {
		t.Fatal("Make survived the rebuild")
	}
}

func TestJPEGTrailingBytesAfterEOIAreDropped(t *testing.T) {
	in := append(encodeJPEG(t), []byte("TRAILING-SECRET-PAYLOAD")...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("TRAILING-SECRET")) {
		t.Fatal("bytes after the end of image survived")
	}
	if _, ok := findKind(res.Report.Removed, KindTrailing); !ok {
		t.Fatal("trailing bytes not reported")
	}
}

func TestJPEGValuesOnlyWithIncludeValues(t *testing.T) {
	in := insertAfterSOI(encodeJPEG(t), jpegSegment(0xFE, []byte("private text")))
	quiet := mustClean(t, in, Options{})
	if f, _ := findKind(quiet.Report.Removed, KindComment); f.Value != "" {
		t.Fatal("value present without IncludeValues")
	}
	loud := mustClean(t, in, Options{IncludeValues: true})
	if f, _ := findKind(loud.Report.Removed, KindComment); f.Value != "private text" {
		t.Fatalf("value = %q, want the comment text with IncludeValues", f.Value)
	}
}

func TestJPEGTruncatedIsRefused(t *testing.T) {
	orig := encodeJPEG(t)
	for _, cut := range []int{3, len(orig) / 2, len(orig) - 2} {
		_, err := Clean(context.Background(), orig[:cut], Options{})
		if !errors.Is(err, ErrMalformed) {
			t.Fatalf("cut at %d: err = %v, want ErrMalformed", cut, err)
		}
	}
}

func TestJPEGCleaningTwiceChangesNothing(t *testing.T) {
	in := insertAfterSOI(encodeJPEG(t), jpegSegment(0xE1, append([]byte("Exif\x00\x00"), tiffBlock(3)...)))
	first := mustClean(t, in, Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("second clean changed the bytes")
	}
	for _, f := range second.Report.Removed {
		if f.Kind != KindOrientation {
			t.Fatalf("second clean removed %v", f)
		}
	}
}

func encodePNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradient(20, 12)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPNGRemovesTextAndTimeKeepsPixels(t *testing.T) {
	orig := encodePNG(t)
	in := insertBeforeIEND(orig,
		pngChunk("tEXt", []byte("Author\x00Jane Example")),
		pngChunk("tIME", []byte{7, 0xE8, 1, 2, 3, 4, 5}),
		pngChunk("eXIf", tiffBlock(0)),
		pngChunk("zTXt", append([]byte("Comment\x00\x00"), 0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01)),
	)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("Jane Example")) || bytes.Contains(res.Data, []byte("tIME")) {
		t.Fatal("text or time chunk survived")
	}
	if _, ok := findKind(res.Report.Removed, KindAuthor); !ok {
		t.Error("author text not reported")
	}
	if _, ok := findKind(res.Report.Removed, KindDates); !ok {
		t.Error("time chunk not reported")
	}
	want, err := png.Decode(bytes.NewReader(orig))
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(res.Data))
	if err != nil {
		t.Fatalf("standard decoder rejected output: %v", err)
	}
	if !samePixels(want, got) {
		t.Fatal("decoded pixels differ after cleaning")
	}
}

// samePixels reports whether two decoded images have the same size and the same
// RGBA values at every point.
func samePixels(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	ra := image.NewRGBA(a.Bounds())
	rb := image.NewRGBA(b.Bounds())
	draw.Draw(ra, ra.Bounds(), a, a.Bounds().Min, draw.Src)
	draw.Draw(rb, rb.Bounds(), b, b.Bounds().Min, draw.Src)
	return bytes.Equal(ra.Pix, rb.Pix)
}

func TestPNGBadCRCIsRefused(t *testing.T) {
	in := encodePNG(t)
	in[len(in)-1] ^= 0xFF // breaks the IEND CRC
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

func TestPNGUnknownCriticalChunkIsUnsupported(t *testing.T) {
	in := insertBeforeIEND(encodePNG(t), pngChunk("ZZZZ", []byte{1}))
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestGIFCommentRemovedFramesKept(t *testing.T) {
	var buf bytes.Buffer
	// Encode two frames through the standard library, then insert a comment.
	frames := &gif.GIF{}
	for i := 0; i < 2; i++ {
		p := image.NewPaletted(image.Rect(0, 0, 8, 8), palette4())
		p.Pix[i] = 1
		frames.Image = append(frames.Image, p)
		frames.Delay = append(frames.Delay, 5)
	}
	if err := gif.EncodeAll(&buf, frames); err != nil {
		t.Fatal(err)
	}
	orig := buf.Bytes()
	// Insert the comment right after the 13-byte header and global table.
	at := bytes.IndexByte(orig, 0x21)
	in := append(append([]byte(nil), orig[:at]...), gifComment("tagged by camera")...)
	in = append(in, orig[at:]...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("tagged by camera")) {
		t.Fatal("comment survived")
	}
	wantGIF, err := gif.DecodeAll(bytes.NewReader(orig))
	if err != nil {
		t.Fatal(err)
	}
	gotGIF, err := gif.DecodeAll(bytes.NewReader(res.Data))
	if err != nil {
		t.Fatalf("standard decoder rejected output: %v", err)
	}
	if len(gotGIF.Image) != len(wantGIF.Image) {
		t.Fatalf("frames = %d, want %d", len(gotGIF.Image), len(wantGIF.Image))
	}
	for i := range wantGIF.Image {
		if !bytes.Equal(wantGIF.Image[i].Pix, gotGIF.Image[i].Pix) {
			t.Fatalf("frame %d pixels differ", i)
		}
	}
}

// palette4 is a four-colour palette for the generated GIF frames.
func palette4() color.Palette {
	return color.Palette{color.Black, color.White, color.NRGBA{R: 200, A: 255}, color.NRGBA{B: 200, A: 255}}
}

func TestJPEGRemovesXMPPacket(t *testing.T) {
	xmp := []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta>JANE-XMP-PACKET</x:xmpmeta>")
	in := insertAfterSOI(encodeJPEG(t), jpegSegment(0xE1, xmp))
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("JANE-XMP-PACKET")) {
		t.Fatal("XMP packet survived")
	}
	if _, ok := findKind(res.Report.Removed, KindXMP); !ok {
		t.Fatal("XMP packet not reported")
	}
}
