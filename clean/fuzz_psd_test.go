package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzPSD feeds mutated PSD and PSB files to Clean. Every call must return a
// result or a typed error, never panic, and a result must clean again to itself.
func FuzzPSD(f *testing.F) {
	f.Add(buildPSD(psdSpec{merged: psdRawMerged()}))
	f.Add(psdCanaryFile(false))
	f.Add(psdCanaryFile(true))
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
