package clean

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"testing"
)

// FuzzGzip feeds the gzip cleaner compressed streams built from valid and damaged
// parts. No input may panic, every refusal is a typed error, and the output of a
// clean cleans to itself. Run with: GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzGzip$' -fuzztime=60s ./clean
func FuzzGzip(f *testing.F) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Header = gzip.Header{Name: "CANARY7731", Comment: "c", ModTime: tinyTime()}
	_, _ = zw.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	_ = zw.Close()
	f.Add(buf.Bytes())
	f.Add(append(append([]byte(nil), buf.Bytes()...), []byte("tail")...))
	f.Add(append(append([]byte(nil), buf.Bytes()...), buf.Bytes()...))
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
