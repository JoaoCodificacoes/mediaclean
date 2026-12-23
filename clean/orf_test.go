package clean

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestORFRefused checks that Olympus ORF files, in both byte orders, are refused
// as camera raw files. The Olympus E-10 sample starts with "MMOR", which the
// signature check used to miss; it fell through to "no known signature".
func TestORFRefused(t *testing.T) {
	for _, magic := range []string{"IIRO", "IIRS", "MMOR"} {
		data := []byte(magic + "\x08\x00\x00\x00" + strings.Repeat("\x00", 64))
		_, err := Clean(context.Background(), data, Options{})
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "ORF") {
			t.Fatalf("%s: want ErrUnsupported naming ORF, got %v", magic, err)
		}
	}
}
