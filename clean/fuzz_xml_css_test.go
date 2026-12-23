package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzXML feeds the XML cleaner damaged and valid documents. No input may panic,
// every refusal is a typed error, and the output of a clean cleans to itself.
// Run with: GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzXML$' -fuzztime=60s ./clean
func FuzzXML(f *testing.F) {
	f.Add([]byte(`<?xml version="1.0"?><!-- c --><r xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:x a="CANARY7731">t</dc:x><v xmlns="urn:v">k</v></r>`))
	f.Add([]byte(`<r><?xml-stylesheet href="s.xsl"?><a><b/></a></r>`))
	f.Add([]byte(`<!DOCTYPE r [<!ENTITY e "x">]><r>&e;</r>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatXML)
	})
}

// FuzzCSS feeds the CSS cleaner damaged and valid style sheets, under the same
// rules as FuzzXML.
// Run with: GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzCSS$' -fuzztime=60s ./clean
func FuzzCSS(f *testing.F) {
	f.Add([]byte("/*! CANARY7731 */ a { color: red } @import url(x.css); .b { background: url(CANARY7731.png) }"))
	f.Add([]byte("@media (min-width: 1px) { p { margin: 0 } } @tailwind base;"))
	f.Add([]byte(`a[href^="x"] { content: "}" } @font-face { font-family: f; src: url("#f") }`))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatCSS)
	})
}

// checkTypedAndIdempotent cleans data with a bounded budget. A refusal must be a
// typed error. An accepted result must be in the expected format and clean again
// to the same bytes, with nothing removed the second time.
func checkTypedAndIdempotent(t *testing.T, data []byte, want Format) {
	opts := Options{MaxDecompressedBytes: 1 << 20}
	res, err := Clean(context.Background(), data, opts)
	if err != nil {
		if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) &&
			!errors.Is(err, ErrEncrypted) && !errors.Is(err, ErrLimit) {
			t.Fatalf("untyped error: %v", err)
		}
		return
	}
	if res.Format != want {
		return // detected as another format; that format's own fuzz target covers it
	}
	again, err := Clean(context.Background(), res.Data, opts)
	if err != nil {
		t.Fatalf("output of Clean does not clean again: %v", err)
	}
	if !bytes.Equal(again.Data, res.Data) {
		t.Fatal("cleaning is not idempotent")
	}
	if len(again.Report.Removed) != 0 {
		t.Fatalf("second clean removed %+v", again.Report.Removed)
	}
}
