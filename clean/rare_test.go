package clean

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// TestRareAudioRefused checks that each rare audio format is refused with its own
// reason, both at the start of a file and after an ID3v2 tag.
func TestRareAudioRefused(t *testing.T) {
	// The signatures and names are written out here, not read from rareAudio, so
	// that a changed table entry is caught.
	cases := []struct{ magic, name string }{
		{"MAC ", "APE (Monkey's Audio)"},
		{"tBaK", "TAK"},
		{"MP+", "Musepack SV7"},
		{"MPCK", "Musepack SV8"},
		{"wvpk", "WavPack"},
	}
	id3 := []byte("ID3\x03\x00\x00\x00\x00\x00\x00")
	for _, r := range cases {
		body := append([]byte(r.magic), bytes.Repeat([]byte{0x11}, 64)...)
		for _, in := range [][]byte{body, append(append([]byte(nil), id3...), body...)} {
			res, err := Clean(context.Background(), in, Options{})
			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("%s: err = %v, want ErrUnsupported", r.name, err)
			}
			if !strings.Contains(err.Error(), r.name) {
				t.Fatalf("%s: refusal does not name the format: %v", r.name, err)
			}
			if res.Data != nil {
				t.Fatalf("%s: refused input returned data", r.name)
			}
		}
	}
}
