package clean

import (
	"bytes"
	"context"
	"errors"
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

// TestCSSLocalURLsRemoved checks url() and @import targets that name a local
// file are removed and reported. A fragment (#id) inside the document is kept.
func TestCSSLocalURLsRemoved(t *testing.T) {
	res := mustCSS(t, `@import "CANARY7731.css";
.a { background: url(CANARY7731.png); }
.b { background: url("CANARY7731 local.png"); }
.c { fill: url(#grad); color: blue; }
`)
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a local target survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("url(#grad)")) {
		t.Fatalf("in-document fragment url dropped:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("blue")) {
		t.Fatal("a plain declaration beside a dropped url was lost")
	}
}

// TestCSSExternalURLsRemoved checks network and data targets are dropped.
func TestCSSExternalURLsRemoved(t *testing.T) {
	res := mustCSS(t, `@import url(https://example.com/CANARY7731.css);
.a { background: url(https://example.com/CANARY7731.png); }
.b { background-image: url(file:///home/CANARY7731.png); }
.c { color: green; }
`)
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("an external target survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte("green")) {
		t.Fatal("the rule without a reference was dropped")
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
	for _, in := range []string{"{}", "p { background: url(CANARY7731.png) }", "@charset \"x\";"} {
		if _, err := Clean(context.Background(), []byte(in), Options{}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%q: err = %v, want ErrUnsupported", in, err)
		}
	}
}
