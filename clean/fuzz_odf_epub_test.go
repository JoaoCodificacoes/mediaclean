package clean

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"testing"
	"time"
)

// typedRefusal reports whether err is one of the typed errors Clean returns.
func typedRefusal(err error) bool {
	return errors.Is(err, ErrUnsupported) || errors.Is(err, ErrMalformed) ||
		errors.Is(err, ErrEncrypted) || errors.Is(err, ErrLimit)
}

// checkCleanFixedPoint cleans data, and when that works, checks that the output
// cleans to itself with nothing left to remove.
func checkCleanFixedPoint(t *testing.T, data []byte) {
	t.Helper()
	opts := Options{MaxDecompressedBytes: 1 << 20, MaxEntries: 20000}
	res, err := Clean(context.Background(), data, opts)
	if err != nil {
		if !typedRefusal(err) {
			t.Fatalf("untyped error: %v", err)
		}
		return
	}
	again, err := Clean(context.Background(), res.Data, opts)
	if err != nil {
		t.Fatalf("output of Clean does not clean again: %v", err)
	}
	if !bytes.Equal(again.Data, res.Data) {
		t.Fatal("cleaning is not idempotent")
	}
}

// FuzzODFXML feeds the XML tree builder arbitrary bytes. The tree must parse
// without panicking, and serialising it and parsing again must give the same
// bytes, so an edit that is written out cannot change the structure.
func FuzzODFXML(f *testing.F) {
	f.Add([]byte(`<?xml version="1.0"?><a:b xmlns:a="urn:a" a:x="1">t&amp;&#x41;<!--c--></a:b>`))
	f.Add([]byte(`<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8"/></head></html>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		j := newJob(context.Background(), Options{MaxEntries: 20000}.withDefaults(), FormatODF)
		root, err := parseXML(j, data)
		if err != nil {
			if !typedRefusal(err) {
				t.Fatalf("untyped error: %v", err)
			}
			return
		}
		once := serializeXML(root)
		j2 := newJob(context.Background(), Options{MaxEntries: 20000}.withDefaults(), FormatODF)
		root2, err := parseXML(j2, once)
		if err != nil {
			t.Fatalf("serialised XML does not parse: %v", err)
		}
		if twice := serializeXML(root2); !bytes.Equal(once, twice) {
			t.Fatal("serialising twice changes the XML")
		}
	})
}

// FuzzODF feeds the OpenDocument cleaner packages built from valid and damaged
// parts. No input may panic, every refusal is typed, and cleaning is a fixed point.
func FuzzODF(f *testing.F) {
	files, order := odfTestFiles(f, odtMIME)
	f.Add(odfPackage(f, files, order, true))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkCleanFixedPoint(t, data)
	})
}

// FuzzEPUB feeds the EPUB cleaner packages built from valid and damaged parts.
func FuzzEPUB(f *testing.F) {
	files, order := epubTestFiles(f)
	f.Add(epubPackage(f, files, order))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkCleanFixedPoint(t, data)
	})
}

// TestODFEPUBHostile cuts the planted packages at many lengths and flips bits
// at seeded positions. Each damaged file is either cleaned or refused with a
// typed error; none may panic or take long.
func TestODFEPUBHostile(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	odf := odfPackage(t, files, order, true)
	efiles, eorder := epubTestFiles(t)
	epub := epubPackage(t, efiles, eorder)
	rng := rand.New(rand.NewSource(7731))
	start := time.Now()
	for _, base := range [][]byte{odf, epub} {
		for n := 0; n < len(base); n += 97 {
			checkCleanFixedPoint(t, base[:n])
		}
		for i := 0; i < 400; i++ {
			damaged := append([]byte(nil), base...)
			// Half the flips land in the first 128 bytes, where the local headers
			// and the mimetype member are.
			span := len(damaged)
			if i%2 == 0 && span > 128 {
				span = 128
			}
			damaged[rng.Intn(span)] ^= byte(1 << uint(rng.Intn(8)))
			checkCleanFixedPoint(t, damaged)
		}
	}
	if d := time.Since(start); d > 60*time.Second {
		t.Fatalf("hostile inputs took %v", d)
	}
}

// A member that inflates far past the decompression limit is refused with a
// limit error. The archive is small; the output it would produce is not built.
func TestODFDecompressionBombRefused(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	files["content.xml"] = bytes.Repeat([]byte{' '}, 8<<20)
	in := odfPackage(t, files, order, false)
	_, err := Clean(context.Background(), in, Options{MaxDecompressedBytes: 1 << 20})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}
