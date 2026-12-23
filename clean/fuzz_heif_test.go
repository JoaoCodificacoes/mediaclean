package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzHEIF checks the HEIF and AVIF parser: no input panics, every refusal is a
// typed error, and cleaning an output again changes nothing. The seeds are
// built by the tests (richHEIF and an AV1 item), so the fuzzer starts from
// files that reach every branch.
// Run with: GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzHEIF$' -fuzztime=60s ./clean
func FuzzHEIF(f *testing.F) {
	f.Add(richHEIF().bytes())
	f.Add(tFile{brand: "avif", items: []tItem{{id: 1, typ: "av01", data: av1OBU(2, nil)}},
		props: [][]byte{tBox("av1C", []byte{0x81, 0, 0x0C, 0})}}.bytes())
	f.Add(tFile{items: []tItem{{id: 1, typ: "hvc1", method: 1, data: lenPrefixed(nal(19, []byte("S")))}},
		props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS"))))}, noMdat: true, ilocVer: 1}.bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Clean(context.Background(), data, Options{})
		if err != nil {
			if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) &&
				!errors.Is(err, ErrEncrypted) && !errors.Is(err, ErrLimit) {
				t.Fatalf("untyped error: %v", err)
			}
			return
		}
		again, err := Clean(context.Background(), res.Data, Options{})
		if err != nil {
			t.Fatalf("output of Clean does not clean again: %v", err)
		}
		if !bytes.Equal(again.Data, res.Data) {
			t.Fatalf("cleaning is not idempotent for %s", res.Format)
		}
	})
}
