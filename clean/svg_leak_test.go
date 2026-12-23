package clean

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"regexp"
	"testing"
)

// toNRGBA copies a decoded picture into one pixel format for comparison.
func toNRGBA(img image.Image) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(b)
	draw.Draw(out, b, img, b.Min, draw.Src)
	return out
}

// The tests below plant a canary in each place an SVG can hold text or a
// reference. The canary must be absent from the output, and every reference that
// is kept must be local (a fragment) or an embedded raster image that was cleaned.

func TestSVGRemovesDataAttributeAndExternalHref(t *testing.T) {
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="9" height="9">` +
		`<g data-author="CANARY7731"><image xlink:href="file:///home/CANARY7731/x.png" width="1" height="1"/>` +
		`<image href="CANARY7731/rel.png" width="1" height="1"/><rect width="5" height="5"/></g></svg>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("canary survived: %s", res.Data)
	}
	if _, ok := findKind(res.Report.Removed, KindUserData); !ok {
		t.Fatal("data-* attribute not reported")
	}
	if n := countKind(res.Report.Removed, KindProvenance); n < 2 {
		t.Fatalf("external references reported %d times, want 2 (%+v)", n, res.Report.Removed)
	}
	if !bytes.Contains(res.Data, []byte("<rect")) {
		t.Fatal("drawing lost")
	}
}

func TestSVGRemovesExternalCSSButKeepsFragments(t *testing.T) {
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` +
		`<defs><linearGradient id="g"/></defs>` +
		`<rect fill="url(#g)" style="fill:url(file:///CANARY7731/a.png)" width="1" height="1"/>` +
		`<style>@import url(https://example.invalid/CANARY7731.css); .a{fill:red}</style>` +
		`<use xlink:href="#g"/></svg>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("canary survived: %s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte(`fill="url(#g)"`)) {
		t.Fatal("local fragment reference was removed")
	}
	if !bytes.Contains(res.Data, []byte(`xlink:href="#g"`)) {
		t.Fatal("local xlink fragment was removed")
	}
	// An external @import costs only its own statement: the good rule stays.
	if !bytes.Contains(res.Data, []byte(".a{fill:red}")) {
		t.Fatal("good rule lost with the external import")
	}
}

func TestSVGRemovesUnknownNamespaceAndDataElements(t *testing.T) {
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:x="urn:example:CANARY7731">` +
		`<x:note x:author="CANARY7731">hi</x:note><rect width="1" height="1" x:tag="CANARY7731" nodeLabel="CANARY7731"/></svg>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("canary survived: %s", res.Data)
	}
	if bytes.Contains(res.Data, []byte("xmlns:x")) {
		t.Fatal("unused namespace declaration kept")
	}
}

// embeddedPNGWithText returns a 4x4 PNG with a tEXt chunk holding text.
func embeddedPNGWithText(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradient(4, 4)); err != nil {
		t.Fatal(err)
	}
	return insertBeforeIEND(buf.Bytes(), pngChunk("tEXt", append([]byte("Comment\x00"), text...)))
}

func TestSVGCleansEmbeddedPNGAndKeepsPixels(t *testing.T) {
	raw := embeddedPNGWithText(t, "CANARY7731 embedded")
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` +
		`<image xlink:href="` + uri + `" width="4" height="4"/></svg>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("canary inside embedded PNG survived (base64 text is not searched, so decode it)")
	}
	m := regexp.MustCompile(`href="data:image/png;base64,([^"]+)"`).FindSubmatch(res.Data)
	if m == nil {
		t.Fatalf("embedded image missing from output: %s", res.Data)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(decoded, []byte("CANARY7731")) {
		t.Fatal("canary survived inside the decoded embedded PNG")
	}
	want, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(decoded))
	if err != nil {
		t.Fatalf("cleaned embedded PNG does not decode: %v", err)
	}
	if !bytes.Equal(toNRGBA(want).Pix, toNRGBA(got).Pix) {
		t.Fatal("embedded picture pixels changed")
	}
}

func TestSVGRefusesEmbeddedImageThatCannotBeCleaned(t *testing.T) {
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("not a png CANARY7731"))
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` +
		`<image xlink:href="` + uri + `"/></svg>`)
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want refusal", err)
	}
}

// countKind sums the counts of every finding of one kind.
func countKind(list []Finding, k Kind) int {
	n := 0
	for _, f := range list {
		if f.Kind == k {
			n += f.Count
		}
	}
	return n
}
