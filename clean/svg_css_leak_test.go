package clean

import (
	"bytes"
	"strings"
	"testing"
)

// svgWithStyle wraps CSS text in a one-rectangle SVG with a style element.
func svgWithStyle(css string) []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9">` +
		`<style>` + css + `</style><rect id="r" class="k" width="5" height="5"/></svg>`)
}

// TestSVGUnreferencedCustomPropertyIsDropped: a custom property that no var() in
// the output reads is text the picture never shows. It is dropped and reported.
func TestSVGUnreferencedCustomPropertyIsDropped(t *testing.T) {
	res := mustClean(t, svgWithStyle(`:root{--a:"CANARY7731"}.k{fill:red}`), Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("unreferenced custom property survived: %s", res.Data)
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatalf("dropped custom property not reported: %+v", res.Report.Removed)
	}
	if !bytes.Contains(res.Data, []byte("fill:red")) {
		t.Fatal("drawing rule lost with the custom property")
	}
}

// TestSVGReferencedCustomPropertyIsKept: a custom property that a var() reads is
// part of the drawing and stays.
func TestSVGReferencedCustomPropertyIsKept(t *testing.T) {
	res := mustClean(t, svgWithStyle(`:root{--c:#123456}.k{fill:var(--c)}`), Options{})
	if !bytes.Contains(res.Data, []byte("--c:#123456")) || !bytes.Contains(res.Data, []byte("var(--c)")) {
		t.Fatalf("referenced custom property dropped: %s", res.Data)
	}
}

// TestSVGCustomPropertyReadByAnotherIsKept: --b is read only through --a, which
// is read by a rule. Both are kept, because the picture depends on both.
func TestSVGCustomPropertyReadByAnotherIsKept(t *testing.T) {
	res := mustClean(t, svgWithStyle(`:root{--b:#0000ff;--a:var(--b)}.k{fill:var(--a)}`), Options{})
	if !bytes.Contains(res.Data, []byte("--b:#0000ff")) {
		t.Fatalf("custom property read through another was dropped: %s", res.Data)
	}
}

// TestSVGChainOfUnreadPropertiesIsDropped: --b reads --c, and nothing reads
// --b. After --b is dropped, --c is unread too, so the canary in --c goes.
func TestSVGChainOfUnreadPropertiesIsDropped(t *testing.T) {
	res := mustClean(t, svgWithStyle(`:root{--c:"CANARY7731";--b:var(--c)}.k{fill:red}`), Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("chain of unread custom properties survived: %s", res.Data)
	}
}

// TestSVGCustomPropertyReadInStyleAttributeIsKept: a var() in a style attribute
// also keeps a custom property declared in a style element.
func TestSVGCustomPropertyReadInStyleAttributeIsKept(t *testing.T) {
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9">` +
		`<style>:root{--c:#abcdef}</style><rect width="5" height="5" style="fill:var(--c)"/></svg>`)
	res := mustClean(t, in, Options{})
	if !bytes.Contains(res.Data, []byte("--c:#abcdef")) {
		t.Fatalf("custom property read from a style attribute was dropped: %s", res.Data)
	}
}

// TestSVGSelectorOnRemovedAttributeIsDropped: an attribute selector on data-*
// can never match the output, so the rule goes with its text.
func TestSVGSelectorOnRemovedAttributeIsDropped(t *testing.T) {
	res := mustClean(t, svgWithStyle(`rect[data-x="CANARY7731"]{fill:red}.k{stroke:blue}`), Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("selector on a removed attribute survived: %s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("stroke:blue")) {
		t.Fatal("unrelated rule lost")
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatal("dropped selector not reported")
	}
}

// TestSVGSelectorOnHrefIsDropped: href values can be removed as external, so a
// selector on href would keep the external text.
func TestSVGSelectorOnHrefIsDropped(t *testing.T) {
	res := mustClean(t, svgWithStyle(`[href="file:///CANARY7731"]{fill:red}`), Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("selector on href survived: %s", res.Data)
	}
}

// TestSVGSelectorOnKeptAttributeIsKept: a selector on an attribute the writer
// keeps (fill, class, aria-label) still matches, so it stays.
func TestSVGSelectorOnKeptAttributeIsKept(t *testing.T) {
	res := mustClean(t, svgWithStyle(`rect[fill="red"],rect[class="k"],rect[aria-label="x"]{stroke:blue}`), Options{})
	if !bytes.Contains(res.Data, []byte("rect[class=&#34;k&#34;]")) {
		t.Fatalf("selector on a kept attribute dropped: %s", res.Data)
	}
}

// TestSVGSelectorOnUnknownElementIsDropped: a type selector naming something
// the cleaner does not keep carries text that the output does not need.
func TestSVGSelectorOnUnknownElementIsDropped(t *testing.T) {
	res := mustClean(t, svgWithStyle(`CANARY7731{fill:red}rect{stroke:blue}`), Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("unknown element selector survived: %s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("rect{stroke:blue}")) {
		t.Fatal("rect rule lost")
	}
}

// TestSVGLangSelectorIsKeptAndReported: a :lang() argument is a language tag,
// which is free text. It stays and is listed under Kept.
func TestSVGLangSelectorIsKeptAndReported(t *testing.T) {
	res := mustClean(t, svgWithStyle(`rect:lang(en){fill:red}`), Options{})
	if !bytes.Contains(res.Data, []byte("rect:lang(en)")) {
		t.Fatalf(":lang selector dropped: %s", res.Data)
	}
	if !hasLocationContaining(res.Report.Kept, ":lang()") {
		t.Fatalf(":lang text not listed under Kept: %+v", res.Report.Kept)
	}
}

// TestSVGFontFamilyIsKeptAndReported: font family names are free text kept for
// the picture, so they are listed under Kept (attribute and CSS form).
func TestSVGFontFamilyIsKeptAndReported(t *testing.T) {
	in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9">` +
		`<style>.k{font-family:"Font CANARY7731"}</style><text font-family="Font Two" x="1" y="5">a</text></svg>`)
	res := mustClean(t, in, Options{})
	if !hasLocationContaining(res.Report.Kept, "font-family names kept") {
		t.Fatalf("font-family text not listed under Kept: %+v", res.Report.Kept)
	}
	if !hasLocationContaining(res.Report.Kept, "CSS font-family names kept") {
		t.Fatalf("CSS font-family text not listed under Kept: %+v", res.Report.Kept)
	}
}

// hasLocationContaining reports whether a finding location text contains want.
func hasLocationContaining(list []Finding, want string) bool {
	for _, f := range list {
		if strings.Contains(f.Location, want) {
			return true
		}
	}
	return false
}
