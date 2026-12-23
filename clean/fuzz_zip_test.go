package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzZIP feeds the ZIP cleaner archives built from valid and damaged parts. No
// input may panic, every refusal is a typed error, and the output of a clean
// cleans to itself. Run with: go test -run='^$' -fuzz='^FuzzZIP$' -fuzztime=60s ./clean
func FuzzZIP(f *testing.F) {
	f.Add(buildZIP(nil, nil, nil))
	f.Add(buildZIP([]zipTestEntry{{name: "a.txt", data: []byte("hello"), method: 8}}, []byte("c"), []byte("tail")))
	f.Add(buildZIP([]zipTestEntry{{name: "a", data: []byte("x"), gap: []byte("gap"), comment: []byte("m"), extra: []byte{0x55, 0x54, 1, 0, 0}}}, nil, nil))
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Clean(context.Background(), data, Options{MaxDecompressedBytes: 1 << 20})
		if err != nil {
			if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) &&
				!errors.Is(err, ErrEncrypted) && !errors.Is(err, ErrLimit) {
				t.Fatalf("untyped error: %v", err)
			}
			return
		}
		again, err := Clean(context.Background(), res.Data, Options{MaxDecompressedBytes: 1 << 20})
		if err != nil {
			t.Fatalf("output of Clean does not clean again: %v", err)
		}
		if !bytes.Equal(again.Data, res.Data) {
			t.Fatal("cleaning is not idempotent")
		}
	})
}
