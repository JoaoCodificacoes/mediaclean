package clean

import (
	"context"
	"errors"
	"testing"
)

// adtsFrame is one ADTS frame header (AAC LC, 44.1 kHz, stereo, 9 bytes long)
// followed by a raw data block of end elements.
var adtsFrame = []byte{0xFF, 0xF1, 0x50, 0x80, 0x01, 0x7F, 0xFC, 0x00, 0x00}

// TestADTSRefused checks that a raw ADTS stream is refused rather than passed
// through: its frames can hold encoder names in fill and data stream elements
// that this cleaner cannot locate.
func TestADTSRefused(t *testing.T) {
	in := append(append([]byte(nil), adtsFrame...), adtsFrame...)
	res, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	if res.Data != nil {
		t.Fatal("refused ADTS returned data")
	}
}

// FuzzADTS feeds arbitrary bytes to the ADTS path. Every input must be refused
// or cleaned without a panic.
func FuzzADTS(f *testing.F) {
	f.Add(adtsFrame)
	f.Add([]byte{0xFF, 0xF1})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Clean(context.Background(), data, Options{})
	})
}
