package clean

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// typedRefusal reports whether err is one of the package's typed errors. Any
// other error, or a panic, is a bug for hostile input.
func typedRefusal(err error) bool {
	return errors.Is(err, ErrUnsupported) || errors.Is(err, ErrMalformed) ||
		errors.Is(err, ErrEncrypted) || errors.Is(err, ErrLimit)
}

// cleanHostile cleans data with small limits and checks the contract: a typed
// refusal, or an output that cleans to itself.
func cleanHostile(t *testing.T, data []byte, label string) {
	t.Helper()
	opts := Options{MaxDecompressedBytes: 4 << 20, MaxEntries: 20000}
	res, err := Clean(context.Background(), data, opts)
	if err != nil {
		if !typedRefusal(err) {
			t.Fatalf("%s: untyped error: %v", label, err)
		}
		return
	}
	again, err := Clean(context.Background(), res.Data, opts)
	if err != nil {
		t.Fatalf("%s: output does not clean again: %v", label, err)
	}
	if !bytes.Equal(again.Data, res.Data) {
		t.Fatalf("%s: cleaning is not idempotent", label)
	}
}

// TestOOXMLTruncatedAtManyLengths cuts a package at many lengths. Every cut
// is refused with a typed error or cleans to a stable file.
func TestOOXMLTruncatedAtManyLengths(t *testing.T) {
	data := buildDOCX()
	start := time.Now()
	for n := 0; n < len(data); n += 13 {
		cleanHostile(t, data[:n], "truncated")
	}
	for n := len(data) - 40; n < len(data); n++ {
		if n >= 0 {
			cleanHostile(t, data[:n], "truncated tail")
		}
	}
	if d := time.Since(start); d > 60*time.Second {
		t.Fatalf("truncations took %v", d)
	}
}

// TestOOXMLBitFlipsAreRefusedOrStable flips single bytes across the package.
func TestOOXMLBitFlipsAreRefusedOrStable(t *testing.T) {
	data := buildDOCX()
	for i := 0; i < len(data); i += 37 {
		mut := append([]byte(nil), data...)
		mut[i] ^= 0x5A
		cleanHostile(t, mut, "bit flip")
	}
}

// TestOOXMLDecompressionBombIsLimited: a member that inflates past the limit is
// refused, not read into memory.
func TestOOXMLDecompressionBombIsLimited(t *testing.T) {
	p, ov := docxParts()
	p.putBytes("word/bomb.xml", make([]byte, 8<<20))
	ov["word/bomb.xml"] = ctXMLWord + "document.main+xml"
	data := p.finish(ov)
	_, err := Clean(context.Background(), data, Options{MaxDecompressedBytes: 1 << 20})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}

// TestOOXMLDeepNestingIsRefused: a part nested past the XML depth limit is
// refused with ErrLimit.
func TestOOXMLDeepNestingIsRefused(t *testing.T) {
	p, ov := docxParts()
	deep := xmlDecl + `<w:document ` + ooxWNS + `>` + strings.Repeat("<w:p>", xmlMaxDepth) + strings.Repeat("</w:p>", xmlMaxDepth) + `</w:document>`
	p.put("word/document.xml", deep)
	_, err := Clean(context.Background(), p.finish(ov), Options{})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}

// TestOOXMLRelationshipCyclesTerminate: relationships that point back at the
// root, at the part itself and at each other must not loop.
func TestOOXMLRelationshipCyclesTerminate(t *testing.T) {
	p, ov := docxParts()
	p.put("_rels/.rels", rels(
		[4]string{"rId1", relBase + "officeDocument", "word/document.xml", ""},
		[4]string{"rId2", relBase + "officeDocument", "/word/document.xml", ""},
		[4]string{"rId3", relBase + "styles", "/", ""},
	))
	p.put("word/_rels/document.xml.rels", docxDocRels(
		[4]string{"rId9", relBase + "styles", "document.xml", ""},
		[4]string{"rId10", relBase + "settings", "../word/document.xml", ""},
	))
	cleanHostile(t, p.finish(ov), "cycle")
}

// TestOOXMLMissingRelationshipTargetRefuses: a relationship to a part that is not
// in the package is malformed input.
func TestOOXMLMissingRelationshipTargetRefuses(t *testing.T) {
	p, ov := docxParts()
	p.put("word/_rels/document.xml.rels", docxDocRels(
		[4]string{"rId9", relBase + "styles", "missing.xml", ""},
	))
	_, err := Clean(context.Background(), p.finish(ov), Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestOOXMLManyUnreferencedPartsStayBounded: thousands of unreferenced parts are
// dropped, within the entry limit.
func TestOOXMLManyUnreferencedPartsStayBounded(t *testing.T) {
	p, ov := docxParts()
	for i := 0; i < 2000; i++ {
		name := "word/junk/" + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + ".xml"
		p.put(name, "<j/>")
		ov[name] = "application/xml"
	}
	cleanHostile(t, p.finish(ov), "many parts")
}

// FuzzOOXML feeds the Office cleaner packages built from valid and damaged parts.
// No input may panic, every refusal is a typed error, and cleaning is stable.
// Run with: go test -run='^$' -fuzz='^FuzzOOXML$' -fuzztime=60s ./clean
func FuzzOOXML(f *testing.F) {
	f.Add(buildDOCX())
	x, xo := xlsxParts()
	f.Add(x.finish(xo))
	pp, po := pptxParts()
	f.Add(pp.finish(po))
	f.Fuzz(func(t *testing.T, data []byte) {
		cleanHostile(t, data, "fuzz")
	})
}
