package clean

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// xpsArchive builds an XPS package: an OPC ZIP with the XPS parts. The names
// are the ones XPS writers use (FixedDocSeq.fdseq, Documents/1/Pages/1.fpage).
func xpsArchive(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("<x>CANARY7731</x>")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestXPSRefused checks an XPS or OXPS package is refused with a typed error that
// names XPS, and never cleaned as a plain ZIP. The package must not be written.
func TestXPSRefused(t *testing.T) {
	cases := map[string][]string{
		"XPS with fixed document sequence": {"[Content_Types].xml", "_rels/.rels", "FixedDocSeq.fdseq", "Documents/1/FixedDoc.fdoc", "Documents/1/Pages/1.fpage"},
		"OXPS with lower-case parts":       {"[content_types].xml", "_rels/.rels", "documents/1/fixeddocsequence.fdseq", "documents/1/pages/1.fpage"},
		"XPS without the content types":    {"Documents/1/Pages/1.fpage", "FixedDocSeq.fdseq"},
	}
	for name, parts := range cases {
		t.Run(name, func(t *testing.T) {
			in := xpsArchive(t, parts...)
			res, err := Clean(context.Background(), in, Options{})
			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("err = %v (format %s), want ErrUnsupported", err, res.Format)
			}
			if !strings.Contains(err.Error(), "XPS") {
				t.Fatalf("refusal does not name XPS: %v", err)
			}
			if res.Data != nil {
				t.Fatal("a refused XPS produced output")
			}
		})
	}
}
