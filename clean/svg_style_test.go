package clean

import (
	"bytes"
	"strings"
	"testing"
)

// svgWrap puts a body inside an SVG root with the SVG namespace.
func svgWrap(body string) []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10">` + body + `</svg>`)
}

// TestSVGStyleAttributeKeepsDrawingProperties: a style attribute is cleaned
// declaration by declaration. Colours and local url(#...) references stay; an
// external url, an editor property and a malformed declaration go, and each is
// reported.
func TestSVGStyleAttributeKeepsDrawingProperties(t *testing.T) {
	in := svgWrap(`<rect width="5" height="5" style="fill:#ff0000;stroke:blue;-inkscape-stroke:none;` +
		`fill:url(#g);opacity:0.5;-inkscape-label:CANARY7731 " />` +
		`<rect width="5" height="5" style="fill:url(http://e.invalid/p.svg#a);stroke:#0f0;stroke"/>`)
	res := mustClean(t, in, Options{})
	for _, want := range []string{"fill:#ff0000", "stroke:blue", "fill:url(#g)", "opacity:0.5", "stroke:#0f0"} {
		if !bytes.Contains(res.Data, []byte(want)) {
			t.Fatalf("drawing declaration %q lost: %s", want, res.Data)
		}
	}
	for _, gone := range []string{"inkscape", "e.invalid", "CANARY7731"} {
		if bytes.Contains(res.Data, []byte(gone)) {
			t.Fatalf("%q survived: %s", gone, res.Data)
		}
	}
	if countKind(res.Report.Removed, KindProvenance) < 1 || countKind(res.Report.Removed, KindStructure) < 1 {
		t.Fatalf("dropped style declarations not reported: %+v", res.Report.Removed)
	}
}

// TestSVGStyleElementDropsOnlyTheBadRule: one @import or one external url() costs
// only its own rule, not the whole stylesheet.
func TestSVGStyleElementDropsOnlyTheBadRule(t *testing.T) {
	in := svgWrap(`<style>@import url(e.invalid/x.css); .a{fill:red} .b{fill:url(http://e.invalid/x)} .c{stroke:#00f}</style>` +
		`<rect class="a" width="5" height="5"/>`)
	res := mustClean(t, in, Options{})
	if !bytes.Contains(res.Data, []byte(".a{fill:red}")) || !bytes.Contains(res.Data, []byte(".c{stroke:#00f}")) {
		t.Fatalf("good rules lost: %s", res.Data)
	}
	if bytes.Contains(res.Data, []byte("e.invalid")) || bytes.Contains(res.Data, []byte(".b{")) {
		t.Fatalf("external rule survived: %s", res.Data)
	}
	if countKind(res.Report.Removed, KindProvenance) < 2 {
		t.Fatalf("external CSS not reported: %+v", res.Report.Removed)
	}
}

// TestSVGStyleEscapesAndCommentsCannotHideAnURL: a CSS escape that spells url(
// and a comment that splits the token both name an external file. Both go.
// Comments are removed and reported.
func TestSVGStyleEscapesAndCommentsCannotHideAnURL(t *testing.T) {
	in := svgWrap(`<style>.a{fill:\75rl(http://e.invalid/a)} .b{fill:ur/**/l(http://e.invalid/b)} ` +
		`/* CANARY7731 */ .c{stroke:#123}</style>`)
	res := mustClean(t, in, Options{})
	for _, gone := range []string{"e.invalid", "CANARY7731"} {
		if bytes.Contains(res.Data, []byte(gone)) {
			t.Fatalf("%q survived: %s", gone, res.Data)
		}
	}
	if !bytes.Contains(res.Data, []byte(".c{stroke:#123}")) {
		t.Fatalf("local rule lost: %s", res.Data)
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Fatalf("comment not reported: %+v", res.Report.Removed)
	}
}

// TestSVGStyleAtRulesAndStringsAreHandled: @media keeps its rules; an @font-face
// with an external src loses only that declaration; a semicolon inside a string
// does not end a declaration.
func TestSVGStyleAtRulesAndStringsAreHandled(t *testing.T) {
	in := svgWrap(`<style>@media screen{.m{fill:red}} ` +
		`@font-face{font-family:"F;1";src:url(http://e.invalid/f.woff);font-weight:bold} ` +
		`.s{font-family:"a;b";fill:#abc}</style>`)
	res := mustClean(t, in, Options{})
	if !bytes.Contains(res.Data, []byte("@media screen{")) || !bytes.Contains(res.Data, []byte(".m{fill:red}")) {
		t.Fatalf("media rule lost: %s", res.Data)
	}
	if bytes.Contains(res.Data, []byte("e.invalid")) {
		t.Fatalf("external font survived: %s", res.Data)
	}
	// The XML writer escapes quotes, so compare the text as CSS.
	css := strings.ReplaceAll(string(res.Data), "&#34;", `"`)
	if !strings.Contains(css, `font-family:"a;b";fill:#abc`) {
		t.Fatalf("string with semicolon broke the declaration: %s", res.Data)
	}
}

// TestSVGStyleMalformedIsDroppedNotPassedRaw: an unterminated comment or string
// in a style element drops the element text (reported); the raw text never goes
// through. A malformed declaration in a style attribute is dropped alone.
func TestSVGStyleMalformedIsDroppedNotPassedRaw(t *testing.T) {
	in := svgWrap(`<style>.a{fill:red} /* never closed CANARY7731 .b{fill:blue}</style>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) || bytes.Contains(res.Data, []byte(".a{fill:red}")) {
		t.Fatalf("malformed stylesheet passed through: %s", res.Data)
	}
	if countKind(res.Report.Removed, KindUnknownBlock) < 1 {
		t.Fatalf("malformed stylesheet not reported: %+v", res.Report.Removed)
	}
	in = svgWrap(`<rect width="5" height="5" style="fill:#0a0;CANARY7731:"/>`)
	res = mustClean(t, in, Options{})
	if !bytes.Contains(res.Data, []byte("fill:#0a0")) || bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("declaration handling wrong: %s", res.Data)
	}
}

// TestSVGClassNamesAreReported: a class carries names, as ids do. It is kept (its
// selectors need it) and listed under Kept, so a name in it is never silent.
func TestSVGClassNamesAreReported(t *testing.T) {
	in := svgWrap(`<rect class="CANARY7731 card" width="5" height="5"/>`)
	res := mustClean(t, in, Options{})
	if !bytes.Contains(res.Data, []byte("CANARY7731 card")) {
		t.Fatalf("class kept output changed: %s", res.Data)
	}
	found := false
	for _, f := range res.Report.Kept {
		if f.Kind == KindStructure && strings.Contains(f.Location, "class") {
			found = true
		}
	}
	if !found {
		t.Fatalf("class names not listed under Kept: %+v", res.Report.Kept)
	}
}

// TestSVGStyleTrailingEscapeCannotEatABrace: a declaration value that ends in an
// odd backslash would make the closing brace written after it an escaped
// character, so the output would be malformed CSS. Such a declaration is dropped.
func TestSVGStyleTrailingEscapeCannotEatABrace(t *testing.T) {
	in := svgWrap("<style>.a{fill:0/\\\n} .b{stroke:#123}</style>")
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte(`\}`)) {
		t.Fatalf("a backslash now escapes the closing brace: %s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte(".b{stroke:#123}")) {
		t.Fatalf("the next rule was lost: %s", res.Data)
	}
}
