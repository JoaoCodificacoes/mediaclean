package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzClean checks that no input makes Clean panic, that every refusal is one
// of the typed errors, and that cleaning an output again changes nothing.
// Run with: go test -run='^$' -fuzz='^FuzzClean$' -fuzztime=30s ./clean
func FuzzClean(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xd9"))
	f.Add([]byte("\x89PNG\r\n\x1a\n"))
	f.Add([]byte("GIF89a"))
	f.Add([]byte("fLaC"))
	f.Add([]byte("RIFF\x04\x00\x00\x00WAVE"))
	f.Add([]byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>"))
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
