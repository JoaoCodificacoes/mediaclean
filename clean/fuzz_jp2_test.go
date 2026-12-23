package clean

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

// FuzzJP2 feeds mutated JP2 and raw JPEG 2000 codestreams to Clean. Every call
// must return a result or a typed error, never panic, and a result must clean
// again to itself.
func FuzzJP2(f *testing.F) {
	if cs, err := os.ReadFile("testdata/jp2/gen.j2k"); err == nil {
		f.Add(cs)
		f.Add(jpBasic(cs))
	}
	if jp, err := os.ReadFile("testdata/jp2/gen.jp2"); err == nil {
		f.Add(jp)
	}
	f.Add(synthCodestream(false))
	f.Add(synthCodestream(true))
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
