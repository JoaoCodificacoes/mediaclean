package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzTIFF feeds mutated TIFF files to Clean. Every call must return a result or
// a typed error, never panic, and a result must clean again to itself.
func FuzzTIFF(f *testing.F) {
	f.Add(tifGray(false, false, 9, 7))
	f.Add(tifGray(true, true, 9, 7))
	f.Add(hiddenTIFF(false, false))
	f.Add(hiddenTIFF(true, true))
	f.Add(tiffDNGFile())
	f.Add(tiffDNGFile(tifASCII(0x0110, "Canary-free model")))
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
