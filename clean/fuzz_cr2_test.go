package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzCR2 feeds mutated Canon CR2 files to Clean. Every call must return a result
// or a typed error, never panic, and a result must clean again to itself.
func FuzzCR2(f *testing.F) {
	generated, _ := cr2Generate()
	f.Add(generated)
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
			t.Fatalf("cleaned output is refused: %v", err)
		}
		if !bytes.Equal(again.Data, res.Data) {
			t.Fatal("cleaning is not idempotent")
		}
	})
}
