package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzPDF feeds mutated PDFs to Clean. It checks that nothing panics, that
// every refusal is a typed error, and that a second clean of the output
// changes nothing. Seeds are generated files with object streams, a hybrid
// table, an incremental update and a content stream with comments.
// Run with: go test -run='^$' -fuzz='^FuzzPDF$' -fuzztime=60s ./clean
func FuzzPDF(f *testing.F) {
	f.Add(pdfMake(pdfPlan{catalog: "/Metadata 5 0 R", page: "/PieceInfo << /X (a) >>", extra: []string{pdfStreamBody("/Type /Metadata", []byte("<x/>"))}}))
	f.Add(pdfMake(pdfPlan{content: "% comment\n1 0 0 1 0 0 cm\n", trailer: "/ID [<00> <00>]"}))
	f.Add(pdfObjStmFileForFuzz())
	f.Add(pdfHybridFileForFuzz())
	f.Add([]byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Clean(context.Background(), data, Options{MaxEntries: 20000, MaxDecompressedBytes: 1 << 20})
		if err != nil {
			if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) &&
				!errors.Is(err, ErrEncrypted) && !errors.Is(err, ErrLimit) {
				t.Fatalf("untyped error: %v", err)
			}
			return
		}
		again, err := Clean(context.Background(), res.Data, Options{MaxEntries: 20000, MaxDecompressedBytes: 1 << 20})
		if err != nil {
			t.Fatalf("output does not clean again: %v", err)
		}
		if !bytes.Equal(again.Data, res.Data) {
			t.Fatalf("cleaning is not idempotent")
		}
	})
}

// pdfObjStmFileForFuzz and pdfHybridFileForFuzz adapt the test builders to a
// fuzz seed: a seed has no *testing.T, so they panic on the impossible error
// path instead of failing the test.
func pdfObjStmFileForFuzz() []byte {
	return pdfObjStmFile(nil)
}

func pdfHybridFileForFuzz() []byte {
	return pdfHybridFile(nil)
}
