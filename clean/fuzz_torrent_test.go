package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// FuzzTorrent feeds the torrent cleaner metainfo files built from valid and
// damaged parts. No input may panic, every refusal is a typed error, and the
// output of a clean cleans to itself with the info dictionary unchanged.
// Run with: GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzTorrent$' -fuzztime=60s ./clean
func FuzzTorrent(f *testing.F) {
	torrent, _ := torrentCanaryParts()
	f.Add(torrent)
	f.Add(bDictT(kvT("info", infoV1("source"))))
	f.Add(append(bDictT(kvT("info", infoV1(""))), []byte("tail")...))
	f.Add([]byte("d4:infod4:name1:x12:piece lengthi1e6:pieces0:ee"))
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
