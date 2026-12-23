package clean

import (
	"bytes"
	"context"
	"errors"
	"os"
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
	// Every dictionary type, each with an unlisted key: the mutations start from the allow-list's full coverage.
	f.Add(pdfAllTypesDoc(f))
	f.Add(pdfImageDoc("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter [/FlateDecode /DCTDecode]", zlibBytes(pdfJPEGWithOrientation(f, 6))))
	f.Add(pdfImageDoc("/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceCMYK /BitsPerComponent 8 /Filter /DCTDecode", pdfCMYKFixture(f)))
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

// pdfCMYKFixture returns the CMYK Adobe-marker JPEG used by the image tests.
func pdfCMYKFixture(t testing.TB) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/pdf-cmyk-adobe.jpg")
	if err != nil {
		t.Fatal(err)
	}
	return raw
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
