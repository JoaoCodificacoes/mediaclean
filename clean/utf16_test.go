package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"unicode/utf16"
)

// utf16Bytes encodes text as UTF-16 with a byte order mark, little endian or big.
func utf16Bytes(text string, big bool) []byte {
	out := []byte{0xFF, 0xFE}
	if big {
		out = []byte{0xFE, 0xFF}
	}
	for _, u := range utf16.Encode([]rune(text)) {
		hi, lo := byte(u>>8), byte(u)
		if big {
			out = append(out, hi, lo)
		} else {
			out = append(out, lo, hi)
		}
	}
	return out
}

// TestUTF8BOMAcceptedByXMLCSSAndSVG checks a UTF-8 byte order mark is accepted by
// each text cleaner and is not written to the output.
func TestUTF8BOMAcceptedByXMLCSSAndSVG(t *testing.T) {
	bom := []byte{0xEF, 0xBB, 0xBF}
	cases := []struct {
		name   string
		in     string
		format Format
	}{
		{"XML", `<?xml version="1.0"?><root><item>kept</item></root>`, FormatXML},
		{"CSS", "p { margin: 0; }\n", FormatCSS},
		{"SVG", `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`, FormatSVG},
	}
	for _, c := range cases {
		res, err := Clean(context.Background(), append(append([]byte(nil), bom...), c.in...), Options{})
		if err != nil {
			t.Fatalf("%s with a byte order mark: %v", c.name, err)
		}
		if res.Format != c.format {
			t.Fatalf("%s: format = %s, want %s", c.name, res.Format, c.format)
		}
		if bytes.HasPrefix(res.Data, bom) {
			t.Fatalf("%s: the output still starts with a byte order mark", c.name)
		}
		if _, err := Clean(context.Background(), res.Data, Options{}); err != nil {
			t.Fatalf("%s: the output does not clean again: %v", c.name, err)
		}
	}
}

// TestXMLUTF16Converted checks UTF-16 XML with a byte order mark (both byte orders)
// is converted to UTF-8, its declaration names UTF-8, the content is kept, and the
// comment is removed.
func TestXMLUTF16Converted(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-16"?><root><!--CANARY7731--><item>kept</item></root>`
	for _, big := range []bool{false, true} {
		res, err := Clean(context.Background(), utf16Bytes(src, big), Options{})
		if err != nil {
			t.Fatalf("big=%v: %v", big, err)
		}
		if res.Format != FormatXML {
			t.Fatalf("big=%v: format = %s", big, res.Format)
		}
		if bytes.Contains(res.Data, []byte("CANARY7731")) {
			t.Fatalf("big=%v: the comment survived:\n%s", big, res.Data)
		}
		if !bytes.Contains(res.Data, []byte(`encoding="UTF-8"`)) || bytes.Contains(res.Data, []byte("UTF-16")) {
			t.Fatalf("big=%v: the declaration was not rewritten:\n%s", big, res.Data)
		}
		if !bytes.Contains(res.Data, []byte("<item>kept</item>")) {
			t.Fatalf("big=%v: the content was lost:\n%s", big, res.Data)
		}
		if _, ok := findKind(res.Report.Kept, KindStructure); !ok {
			t.Fatalf("big=%v: the conversion is not listed in the report", big)
		}
	}
}

// TestSVGAndCSSUTF16Converted checks UTF-16 SVG and CSS take the same cleaner as
// their UTF-8 forms: a script inside the SVG is removed, a comment in the CSS is
// removed, and the format is the one the UTF-8 file gets.
func TestSVGAndCSSUTF16Converted(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><script>CANARY7731()</script><rect width="1" height="1"/></svg>`
	res, err := Clean(context.Background(), utf16Bytes(svg, false), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatSVG {
		t.Fatalf("UTF-16 SVG format = %s, want SVG", res.Format)
	}
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a script in the UTF-16 SVG survived:\n%s", res.Data)
	}
	css := "/* CANARY7731 */ p { margin: 0; }\n"
	res, err = Clean(context.Background(), utf16Bytes(css, true), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatCSS || bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("UTF-16 CSS: format %s, data %q", res.Format, res.Data)
	}
}

// TestUTF16BrokenRefused checks UTF-16 bytes that are not text (an unpaired
// surrogate, an odd length) are refused with a typed error, not cleaned.
func TestUTF16BrokenRefused(t *testing.T) {
	for _, in := range [][]byte{
		{0xFF, 0xFE, 0x00, 0xD8, 0x41, 0x00},
		{0xFF, 0xFE, 0x41},
	} {
		_, err := Clean(context.Background(), in, Options{})
		if err == nil || !(errors.Is(err, ErrUnsupported) || errors.Is(err, ErrMalformed)) {
			t.Fatalf("%x: err = %v, want a typed refusal", in, err)
		}
	}
}
