package clean

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// mustCSS cleans a style sheet and fails if it is not accepted as CSS.
func mustCSS(t *testing.T, in string) Result {
	t.Helper()
	res, err := Clean(context.Background(), []byte(in), Options{})
	if err != nil {
		t.Fatalf("Clean(%q): %v", in, err)
	}
	if res.Format != FormatCSS {
		t.Fatalf("format = %s, want CSS", res.Format)
	}
	return res
}

// TestCSSCommentsAndSourceMapRemoved checks comments are removed, a licence
// comment (/*! */) is removed and reported, and a sourceMappingURL inside a
// comment does not survive. The rules around them stay.
func TestCSSCommentsAndSourceMapRemoved(t *testing.T) {
	res := mustCSS(t, "/*! CANARY7731 licence */\na { color: red; }\n/* CANARY7731 note */\np { margin: 0; }\n/*# sourceMappingURL=CANARY7731.css.map */\n")
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a comment survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("color")) || !bytes.Contains(res.Data, []byte("margin")) {
		t.Fatalf("rules dropped:\n%s", res.Data)
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Fatal("comments not reported")
	}
}

// TestCSSRelativeURLsKept checks that a standalone sheet keeps url() and @import
// targets that are relative paths (the image sits beside the sheet) and fragments
// inside the document. Each relative path is a reference the page needs.
func TestCSSRelativeURLsKept(t *testing.T) {
	res := mustCSS(t, `@import "CANARY7731.css";
.a { background: url(CANARY7731.png); }
.b { background: url("../img/CANARY7731 local.png"); }
.c { fill: url(#grad); color: blue; }
`)
	for _, want := range []string{`@import "CANARY7731.css"`, "url(CANARY7731.png)", `url("../img/CANARY7731 local.png")`, "url(#grad)", "blue"} {
		if !bytes.Contains(res.Data, []byte(want)) {
			t.Fatalf("%q dropped:\n%s", want, res.Data)
		}
	}
}

// TestCSSHTTPURLsRemoved checks http and https targets are removed, both in an
// @import and in a declaration, and the rules around them stay. The report lists
// each removal, so a reader sees the remote address was in the file.
func TestCSSHTTPURLsRemoved(t *testing.T) {
	res := mustCSS(t, `@import url(https://example.com/CANARY7731.css);
.a { background: url(https://example.com/CANARY7731.png); }
.b { background: url(http://example.com/CANARY7731.png); }
.c { color: green; }
`)
	if bytes.Contains(res.Data, []byte("CANARY7731")) || bytes.Contains(res.Data, []byte("example.com")) {
		t.Fatalf("an http or https target was kept:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte(".c{color:green}")) {
		t.Fatalf("the rule around the remote targets was dropped:\n%s", res.Data)
	}
	removed := 0
	for _, r := range res.Report.Removed {
		if strings.Contains(r.Location, "external") || strings.Contains(r.Location, "CSS") {
			removed += r.Count
		}
	}
	if removed < 3 {
		t.Fatalf("remote references listed %d times, want at least 3: %+v", removed, res.Report.Removed)
	}
}

// TestCSSLocalPathsRemoved checks the references that leave the sheet's place are
// removed: file:, Windows drive, UNC, protocol-relative, home-directory and other
// URL schemes. The rules around them stay.
func TestCSSLocalPathsRemoved(t *testing.T) {
	res := mustCSS(t, `.a { background: url(file:///home/CANARY7731.png); }
.b { background: url(C:/CANARY7731/x.png); }
.c { background: url(\\\\server\\CANARY7731.png); }
.d { background: url(//example.com/CANARY7731.png); }
.e { background: url(~/CANARY7731.png); }
.f { background: url(/home/CANARY7731-u/x.png); }
.g { background: url(ftp://example.com/CANARY7731.png); }
.h { color: green; }
`)
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a local path survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("green")) {
		t.Fatal("the rule without a reference was dropped")
	}
}

// TestCSSImageSetReferences checks image-set() bare strings follow the same rule
// as url(): a relative string is kept, a local path string is removed.
func TestCSSImageSetReferences(t *testing.T) {
	res := mustCSS(t, `.a { background-image: image-set("CANARY7731.png" 1x, "file:///home/CANARY7731-2x.png" 2x); }
.b { background-image: image-set(url("CANARY7731-keep.png") 1x, "CANARY7731-plain.png" 2x); }
`)
	// A declaration with one removed option is removed whole: image-set cannot
	// drop one of its options and keep the rest.
	if bytes.Contains(res.Data, []byte("CANARY7731-2x")) || bytes.Contains(res.Data, []byte("CANARY7731.png")) {
		t.Fatalf("a declaration with a local path survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte(`image-set(url("CANARY7731-keep.png") 1x, "CANARY7731-plain.png" 2x)`)) {
		t.Fatalf("relative image-set declaration dropped:\n%s", res.Data)
	}
}

// TestCSSDataURISVGCleaned checks an SVG data: URI is cleaned by the SVG cleaner:
// the comment inside it is removed and the URI is written back as base64.
func TestCSSDataURISVGCleaned(t *testing.T) {
	res := mustCSS(t, `s { background: url(data:image/svg+xml,%3Csvg%20xmlns='http://www.w3.org/2000/svg'%3E%3C!--CANARY7731--%3E%3C/svg%3E); }
`)
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a comment inside the data URI survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("data:image/svg+xml;base64,")) {
		t.Fatalf("the data URI was not written back:\n%s", res.Data)
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Fatal("the removed comment in the data URI is not reported")
	}
}

// TestCSSDataURIFontKept checks a data: URI of a type the cleaner does not read (a
// font) is kept as written and listed, not silently dropped.
func TestCSSDataURIFontKept(t *testing.T) {
	res := mustCSS(t, "@font-face { font-family: X; src: url(data:font/woff2;base64,d09GMgABAAAAAA==) format(\"woff2\"); }\n")
	if !bytes.Contains(res.Data, []byte("data:font/woff2;base64,d09GMgABAAAAAA==")) {
		t.Fatalf("the font data URI was not kept:\n%s", res.Data)
	}
	found := false
	for _, k := range res.Report.Kept {
		if bytes.Contains([]byte(k.Location), []byte("font/woff2")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("the kept font is not listed: %+v", res.Report.Kept)
	}
}

// TestCSSDataURIMalformedRemoved checks a data: URI that cannot be decoded is
// removed with the declaration that holds it, and the rest of the sheet stays.
func TestCSSDataURIMalformedRemoved(t *testing.T) {
	res := mustCSS(t, `a { background: url(data:image/png;base64,!!!!); }
b { color: green; }
`)
	if bytes.Contains(res.Data, []byte("data:image/png")) || bytes.Contains(res.Data, []byte("!!!!")) {
		t.Fatalf("the malformed data URI survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("green")) {
		t.Fatal("the rule beside it was lost")
	}
}

// TestCSSNotCSSNotDetected checks markup and plain text are not read as CSS.
func TestCSSNotCSSNotDetected(t *testing.T) {
	for _, in := range []string{"<a{ }", "just some words"} {
		if _, err := Clean(context.Background(), []byte(in), Options{}); err == nil {
			t.Fatalf("%q: cleaned as a known format", in)
		} else if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) {
			t.Fatalf("%q: untyped error %v", in, err)
		}
	}
}

// TestCSSIdempotent checks Clean(Clean(x)) == Clean(x), and the second report
// removes nothing.
func TestCSSIdempotent(t *testing.T) {
	first := mustCSS(t, "/*! CANARY7731 */ a { color: red } .b { background: url(CANARY7731.png) }")
	second := mustCSS(t, string(first.Data))
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatalf("second clean changed the output:\n%s\n%s", first.Data, second.Data)
	}
	if len(second.Report.Removed) != 0 {
		t.Fatalf("second clean removed %+v", second.Report.Removed)
	}
}

// TestCSSOrdinaryRulesKept checks a standalone sheet keeps its ordinary
// properties, element selectors and @media rules: only comments, source maps and
// local or external targets are removed from it.
func TestCSSOrdinaryRulesKept(t *testing.T) {
	res := mustCSS(t, "@media (max-width: 600px) { body { font-size: 12px; } }\nh1 + p[lang=en] { margin: 0 auto; -webkit-font-smoothing: antialiased; }\n")
	for _, want := range []string{"@media", "font-size", "h1 + p[lang=en]", "margin", "-webkit-font-smoothing"} {
		if !bytes.Contains(res.Data, []byte(want)) {
			t.Fatalf("%q dropped:\n%s", want, res.Data)
		}
	}
}

// TestCSSEmptyResultRefused checks a sheet with no rules left is refused rather
// than written as an empty file, which could not be read back as CSS.
func TestCSSEmptyResultRefused(t *testing.T) {
	for _, in := range []string{"{}", "p { background: url(file:///home/CANARY7731.png) }", "@charset \"x\";"} {
		if _, err := Clean(context.Background(), []byte(in), Options{}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%q: err = %v, want ErrUnsupported", in, err)
		}
	}
}

// TestCSSDataURIQuotedParenCleaned checks a quoted SVG data: URI that holds a ')'
// inside its quotes (rgba(...)) is read to its closing quote, so the declaration
// is kept and its comment is removed.
func TestCSSDataURIQuotedParenCleaned(t *testing.T) {
	res := mustCSS(t, `a { background: url("data:image/svg+xml;charset=UTF-8,<svg xmlns='http://www.w3.org/2000/svg'><!--CANARY7731--><rect style='fill:rgba(0, 54, 255, 0.13);'/></svg>"); }
b { color: green; }
`)
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a comment inside the quoted data URI survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("green")) {
		t.Fatalf("the rule after it was lost:\n%s", res.Data)
	}
}
