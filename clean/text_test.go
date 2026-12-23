package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestSVGRemovesMetadataAndScriptKeepsShapes(t *testing.T) {
	in := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!-- made by Jane Example -->
<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" width="2" height="2">
<metadata>Jane Example</metadata>
<script>alert("JANE-SCRIPT")</script>
<rect id="r" width="2" height="2" onclick="alert(1)" fill="#fff" inkscape:label="JANE-LABEL"/>
</svg>
`)
	res := mustClean(t, in, Options{})
	for _, bad := range []string{"Jane Example", "JANE-SCRIPT", "onclick", "JANE-LABEL", "inkscape", "made by"} {
		if bytes.Contains(res.Data, []byte(bad)) {
			t.Fatalf("output still holds %q", bad)
		}
	}
	if !bytes.Contains(res.Data, []byte(`<rect`)) || !bytes.Contains(res.Data, []byte(`fill="#fff"`)) {
		t.Fatal("the drawing was not kept")
	}
	if res.Format != FormatSVG {
		t.Fatalf("format = %q, want SVG", res.Format)
	}
}

// A well-formed XML document whose root is not svg is generic XML, cleaned as
// XML (it was refused before generic XML was supported).
func TestSVGNotSVGRootIsGenericXML(t *testing.T) {
	in := []byte(`<?xml version="1.0"?><html><body>hi</body></html>`)
	res := mustClean(t, in, Options{})
	if res.Format != FormatXML {
		t.Fatalf("format = %s, want XML", res.Format)
	}
	if !bytes.Contains(res.Data, []byte("hi")) {
		t.Fatal("content dropped")
	}
}

func TestPNMRemovesCommentKeepsRaster(t *testing.T) {
	raster := []byte{1, 2, 3, 4, 5, 6}
	in := append([]byte("P6\n# made by Jane Example\n2 1\n255\n"), raster...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("Jane Example")) {
		t.Fatal("comment survived")
	}
	if !bytes.HasSuffix(res.Data, raster) {
		t.Fatal("raster changed")
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Fatal("comment not reported")
	}
}

func TestPNMBitmapP1IsUnsupported(t *testing.T) {
	if _, err := Clean(context.Background(), []byte("P1\n2 1\n01\n"), Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestBMPRemovesTrailingBytesKeepsPixels(t *testing.T) {
	// 2x2, 24 bits per pixel: each row is 6 bytes padded to 8.
	pixels := []byte{
		1, 2, 3, 4, 5, 6, 0, 0,
		7, 8, 9, 10, 11, 12, 0, 0,
	}
	file := make([]byte, 54)
	copy(file, "BM")
	binary.LittleEndian.PutUint32(file[2:], uint32(54+len(pixels)))
	binary.LittleEndian.PutUint32(file[10:], 54) // pixel data offset
	binary.LittleEndian.PutUint32(file[14:], 40) // BITMAPINFOHEADER size
	binary.LittleEndian.PutUint32(file[18:], 2)  // width
	binary.LittleEndian.PutUint32(file[22:], 2)  // height
	binary.LittleEndian.PutUint16(file[26:], 1)  // planes
	binary.LittleEndian.PutUint16(file[28:], 24) // bits per pixel
	binary.LittleEndian.PutUint32(file[34:], uint32(len(pixels)))
	in := append(file, pixels...)
	in = append(in, []byte("JANE-TRAILER")...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("JANE-TRAILER")) {
		t.Fatal("bytes after the pixel rows survived")
	}
	if !bytes.HasSuffix(res.Data, pixels) {
		t.Fatal("pixel rows changed")
	}
	if int(binary.LittleEndian.Uint32(res.Data[2:6])) != len(res.Data) {
		t.Fatal("BMP size field does not match the output")
	}
}

// webpChunk builds a RIFF chunk with padding for odd bodies.
func webpChunk(id string, body []byte) []byte {
	out := append([]byte(id), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func TestWebPRemovesEXIFAndXMPKeepsImage(t *testing.T) {
	vp8x := make([]byte, 10)
	vp8x[0] = 0x08 | 0x04               // EXIF and XMP present
	vp8x[4], vp8x[5], vp8x[6] = 1, 0, 0 // width-1 = 1 (2 pixels)
	vp8x[7], vp8x[8], vp8x[9] = 0, 0, 0 // height-1 = 0 (1 pixel)
	image := []byte{0x30, 0x01, 0x00, 0x9d, 0x01, 0x2a, 1, 2, 3, 4}
	tiff := tiffBlock(0)
	var body []byte
	body = append(body, []byte("WEBP")...)
	body = append(body, webpChunk("VP8X", vp8x)...)
	body = append(body, webpChunk("VP8 ", image)...)
	body = append(body, webpChunk("EXIF", tiff)...)
	body = append(body, webpChunk("XMP ", []byte("<x>JANE-XMP</x>"))...)
	in := append([]byte("RIFF"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(in[4:8], uint32(len(body)))
	in = append(in, body...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("JANE-XMP")) || bytes.Contains(res.Data, []byte("CAM")) {
		t.Fatal("XMP or EXIF text survived")
	}
	if !bytes.Contains(res.Data, image) {
		t.Fatal("image chunk changed")
	}
	if int(binary.LittleEndian.Uint32(res.Data[4:8])) != len(res.Data)-8 {
		t.Fatal("RIFF size does not match the output")
	}
	// The VP8X flags must match the chunks that are left: no EXIF, no XMP.
	flags := res.Data[12+8]
	if flags&0x08 != 0 || flags&0x04 != 0 {
		t.Fatalf("VP8X still claims EXIF or XMP: flags %#x", flags)
	}
}

// wellFormed reports whether data is XML that a standard parser accepts. Outside
// the root element the raw bytes must be literal white space: XML does not allow
// character references there, and the standard decoder alone does not report them.
func wellFormed(data []byte) error {
	d := xml.NewDecoder(bytes.NewReader(data))
	depth, sawRoot := 0, false
	var last int64
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		off := d.InputOffset()
		switch tok.(type) {
		case xml.StartElement:
			depth++
			sawRoot = true
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 {
				for _, b := range data[last:off] {
					if b != ' ' && b != '\t' && b != '\r' && b != '\n' {
						return fmt.Errorf("text %q outside the root element", data[last:off])
					}
				}
			}
		}
		last = off
	}
	if !sawRoot {
		return errors.New("no root element")
	}
	return nil
}

func TestWellFormedRejectsCharRefOutsideRoot(t *testing.T) {
	// The form the cleaner wrote before the fix: a character reference before the root.
	bad := []byte("<?xml version=\"1.0\"?> &#xA;<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")
	if wellFormed(bad) == nil {
		t.Fatal("the checker accepted a character reference outside the root element")
	}
}

func TestSVGOutputIsWellFormedWithWhitespaceOutsideRoot(t *testing.T) {
	in := []byte("<?xml version=\"1.0\"?>\n<!-- note -->\n\n<svg xmlns=\"http://www.w3.org/2000/svg\">\n  <rect width=\"1\" height=\"1\"/>\n</svg>\n")
	res := mustClean(t, in, Options{})
	if err := wellFormed(res.Data); err != nil {
		t.Fatalf("output is not well-formed XML: %v\n%s", err, res.Data)
	}
}

func TestSVGRemovesTitleAndDescription(t *testing.T) {
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><title>JANE-TITLE</title><desc>JANE-DESC</desc><rect width="1" height="1"/></svg>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("JANE-TITLE")) || bytes.Contains(res.Data, []byte("JANE-DESC")) {
		t.Fatal("title or description text survived")
	}
	if !bytes.Contains(res.Data, []byte("<rect")) {
		t.Fatal("drawing lost")
	}
}
