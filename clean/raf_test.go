package clean

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestRAFRefused checks that a Fujifilm RAF file is refused with its own reason.
// Before this, it fell through to "no known signature".
func TestRAFRefused(t *testing.T) {
	data := []byte("FUJIFILMCCD-RAW 0201FF307000" + strings.Repeat("\x00", 64))
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "RAF") {
		t.Fatalf("RAF: want ErrUnsupported naming RAF, got %v", err)
	}
}
