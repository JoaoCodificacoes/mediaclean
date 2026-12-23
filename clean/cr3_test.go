package clean

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestCR3Refused checks that a Canon CR3 (ISO-BMFF brand "crx ") is refused with
// the reason, and is not cleaned as an MP4, which changes the decoded image.
func TestCR3Refused(t *testing.T) {
	data := []byte("\x00\x00\x00\x18ftypcrx \x00\x00\x00\x01crx isom" + strings.Repeat("\x00", 64))
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "CR3") {
		t.Fatalf("CR3: want ErrUnsupported naming CR3, got %v", err)
	}
}
