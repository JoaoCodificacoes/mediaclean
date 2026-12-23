package clean

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzTAR feeds the TAR cleaner archives built from valid and damaged parts. No
// input may panic, every refusal is a typed error, and the output of a clean
// cleans to itself. Run with: GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzTAR$' -fuzztime=60s ./clean
func FuzzTAR(f *testing.F) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	_ = w.WriteHeader(&tar.Header{Name: "a.txt", Mode: 0644, Size: 3, Uname: "CANARY7731", Typeflag: tar.TypeReg})
	_, _ = w.Write([]byte("abc"))
	_ = w.WriteHeader(&tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "a.txt"})
	_ = w.Close()
	f.Add(buf.Bytes())
	f.Add(append(append([]byte(nil), buf.Bytes()...), []byte("tail")...))
	f.Add(make([]byte, 1024))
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
