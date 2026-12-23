package clean

import (
	"bytes"
	"context"
	"encoding/ascii85"
	"errors"
	"image/jpeg"
	"os"
	"testing"
)

// pdfJPEGWithOrientation returns a small JPEG whose Exif block says orient.
func pdfJPEGWithOrientation(t testing.TB, orient uint16) []byte {
	t.Helper()
	base := pdfJPEGPlain(t)
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, // header, IFD0 at 8
		1, 0, // one entry
		0x12, 0x01, 3, 0, 1, 0, 0, 0, byte(orient), 0, 0, 0, // orientation
		0, 0, 0, 0} // no next IFD
	body := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, byte((len(body) + 2) >> 8), byte(len(body) + 2)}
	seg = append(seg, body...)
	return insertAfterSOI(base, seg)
}

// pdfJPEGPlain returns the small test JPEG without metadata.
func pdfJPEGPlain(t testing.TB) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradient(16, 12), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pdfImageDoc returns a page that draws one image object with the given dictionary entries and data.
func pdfImageDoc(imgDict string, data []byte) []byte {
	return pdfMake(pdfPlan{
		content: "q 200 0 0 200 0 0 cm /Im1 Do Q\n",
		res:     "<< /XObject << /Im1 5 0 R >> >>",
		extra:   []string{pdfStreamBody(imgDict, data)},
	})
}

// pdfImageBytes returns the data of the first image stream in out (the bytes
// between its stream keyword and endstream), and the dictionary text before it.
func pdfImageBytes(t *testing.T, out []byte) (data []byte, dict string) {
	t.Helper()
	i := bytes.Index(out, []byte("/Subtype /Image"))
	if i < 0 {
		i = bytes.Index(out, []byte("/Image"))
	}
	if i < 0 {
		t.Fatalf("no image in output")
	}
	s := bytes.Index(out[i:], []byte("stream"))
	if s < 0 {
		t.Fatalf("image has no stream")
	}
	start := i + s + len("stream")
	if out[start] == '\r' {
		start++
	}
	if out[start] == '\n' {
		start++
	}
	e := bytes.Index(out[start:], []byte("endstream"))
	if e < 0 {
		t.Fatalf("image stream has no endstream")
	}
	o := bytes.LastIndex(out[:i], []byte(" obj"))
	if o < 0 {
		o = 0
	}
	return out[start : start+e], string(out[o : i+s])
}

// TestPDFDCTImageStaysJPEG checks that an image written as DCTDecode is still a
// JPEG after cleaning: the output must decode to the same size, not be Flate
// data. This failed before the image kept its own filter.
func TestPDFDCTImageStaysJPEG(t *testing.T) {
	src := pdfImageDoc("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", pdfJPEGPlain(t))
	res := mustClean(t, src, Options{})
	data, dict := pdfImageBytes(t, res.Data)
	if !bytes.Contains([]byte(dict), []byte("DCTDecode")) || bytes.Contains([]byte(dict), []byte("FlateDecode")) {
		t.Fatalf("image dictionary = %q, want DCTDecode only", dict)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 16 || cfg.Height != 12 {
		t.Fatalf("output image is not the 16x12 JPEG: %v %+v", err, cfg)
	}
}

// TestPDFDCTOrientationIsRemoved checks that the EXIF orientation is removed:
// PDF viewers ignore it, so it has no meaning in the output.
func TestPDFDCTOrientationIsRemoved(t *testing.T) {
	src := pdfImageDoc("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", pdfJPEGWithOrientation(t, 6))
	res := mustClean(t, src, Options{})
	data, _ := pdfImageBytes(t, res.Data)
	if bytes.Contains(data, []byte("Exif")) {
		t.Fatal("EXIF block survived in a PDF image")
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
		t.Fatalf("output JPEG does not decode: %v", err)
	}
}

// TestPDFDCTFilterChains checks the image's own filters are decoded before the
// JPEG cleaner runs, for the chains the allow-list accepts.
func TestPDFDCTFilterChains(t *testing.T) {
	jp := pdfJPEGWithOrientation(t, 3)
	var a85 bytes.Buffer
	enc := ascii85.NewEncoder(&a85)
	_, _ = enc.Write(jp)
	_ = enc.Close()
	a85.WriteString("~>")
	cases := map[string]struct {
		dict string
		data []byte
	}{
		"flate then DCT":   {"/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter [/FlateDecode /DCTDecode]", zlibBytes(jp)},
		"ASCII85 then DCT": {"/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter [/ASCII85Decode /DCTDecode]", a85.Bytes()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res := mustClean(t, pdfImageDoc(c.dict, c.data), Options{})
			data, dict := pdfImageBytes(t, res.Data)
			if bytes.Contains([]byte(dict), []byte("FlateDecode")) || bytes.Contains([]byte(dict), []byte("ASCII85")) {
				t.Fatalf("output still names the decoded filter: %q", dict)
			}
			if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
				t.Fatalf("output is not a JPEG: %v", err)
			}
		})
	}
}

// TestPDFDCTColorTransformIsKept checks that ColorTransform, which changes how
// the colours are read, is kept, and that other decode parameters are dropped.
func TestPDFDCTColorTransformIsKept(t *testing.T) {
	src := pdfImageDoc("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /DecodeParms << /ColorTransform 0 /Junk ("+pdfCanary+") >>", pdfJPEGPlain(t))
	res := mustClean(t, src, Options{})
	_, dict := pdfImageBytes(t, res.Data)
	if !bytes.Contains([]byte(dict), []byte("/ColorTransform 0")) {
		t.Fatalf("ColorTransform lost: %q", dict)
	}
	if bytes.Contains(res.Data, []byte(pdfCanary)) {
		t.Fatal("unlisted DecodeParms entry survived")
	}
}

// TestPDFCMYKAdobeJPEG checks that a CMYK JPEG with an Adobe marker is cleaned
// and still decodes as CMYK.
func TestPDFCMYKAdobeJPEG(t *testing.T) {
	raw, err := os.ReadFile("testdata/pdf-cmyk-adobe.jpg")
	if err != nil {
		t.Fatal(err)
	}
	src := pdfImageDoc("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceCMYK /BitsPerComponent 8 /Decode [1 0 1 0 1 0 1 0] /Filter /DCTDecode", raw)
	res := mustClean(t, src, Options{})
	data, dict := pdfImageBytes(t, res.Data)
	if !bytes.Contains([]byte(dict), []byte("/Decode [1 0 1 0 1 0 1 0]")) {
		t.Fatalf("Decode array lost: %q", dict)
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("CMYK output does not decode: %v", err)
	}
}

// TestPDFSMaskIsKept checks that an image's soft mask is cleaned as an image and kept.
func TestPDFSMaskIsKept(t *testing.T) {
	smask := pdfFlateStream("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceGray /BitsPerComponent 8", make([]byte, 16*12))
	src := pdfMake(pdfPlan{
		content: "q 200 0 0 200 0 0 cm /Im1 Do Q\n",
		res:     "<< /XObject << /Im1 5 0 R >> >>",
		extra: []string{
			pdfStreamBody("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /SMask 6 0 R", pdfJPEGPlain(t)),
			smask,
		},
	})
	res := mustClean(t, src, Options{})
	if !bytes.Contains(res.Data, []byte("/SMask")) {
		t.Fatal("SMask reference dropped")
	}
}

// TestPDFInlineDCTImageIsRefused checks that an inline JPEG image is refused:
// its data would be copied with its EXIF block, and inline images are not cleaned yet.
func TestPDFInlineDCTImageIsRefused(t *testing.T) {
	src := pdfMake(pdfPlan{
		content: "q 16 0 0 12 0 0 cm BI /W 16 /H 12 /BPC 8 /CS /RGB /F /DCT ID " + string(pdfJPEGPlain(t)) + " EI Q\n",
	})
	_, err := Clean(context.Background(), src, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// pdfBrokenICC returns an ICC header that says acsp but has no readable tag table.
func pdfBrokenICC() []byte {
	b := make([]byte, 136)
	copy(b[36:40], "acsp")
	b[128] = 0xFF
	b[129] = 0xFF
	return b
}

// TestPDFUnparseableICCUsesAlternate checks that an ICC profile which cannot be
// parsed is replaced by its /Alternate device space when that space matches /N:
// viewers draw with the Alternate in that case, so the rendering is the same.
func TestPDFUnparseableICCUsesAlternate(t *testing.T) {
	icc := pdfFlateStream("/N 3 /Alternate /DeviceRGB", pdfBrokenICC())
	src := pdfMake(pdfPlan{
		content: "/CS1 cs 0 0 1 sc 0 0 10 10 re f\n",
		res:     "<< /ColorSpace << /CS1 5 0 R >> >>",
		extra:   []string{"[/ICCBased 6 0 R]", icc},
	})
	res := mustClean(t, src, Options{})
	if bytes.Contains(res.Data, []byte("ICCBased")) {
		t.Fatal("unparseable profile kept")
	}
}

// TestPDFUnparseableICCWithoutMatchingAlternateIsRefused checks that the
// profile is still refused when the Alternate does not match /N.
func TestPDFUnparseableICCWithoutMatchingAlternateIsRefused(t *testing.T) {
	icc := pdfFlateStream("/N 3 /Alternate /DeviceGray", pdfBrokenICC())
	src := pdfMake(pdfPlan{
		content: "/CS1 cs 0 0 1 sc 0 0 10 10 re f\n",
		res:     "<< /ColorSpace << /CS1 5 0 R >> >>",
		extra:   []string{"[/ICCBased 6 0 R]", icc},
	})
	_, err := Clean(context.Background(), src, Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}
