package clean

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func init() { panicsEscape = true }

// pdfWithNumbers builds a small PDF with numbers chosen by the caller in the
// places a reader adds to an offset.
func pdfWithNumbers(length, prev, startxref, firstObject string) []byte {
	var b bytes.Buffer
	var offs []int
	b.WriteString("%PDF-1.4\n")
	for i, o := range []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Contents 4 0 R>>",
		"<</Length " + length + ">>stream\n0 0 5 5 re f\nendstream"} {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n%s 5\n0000000000 65535 f \n", firstObject)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	if startxref == "" {
		startxref = fmt.Sprint(x)
	}
	fmt.Fprintf(&b, "trailer<</Size 5/Root 1 0 R%s>>\nstartxref\n%s\n%%%%EOF\n", prev, startxref)
	return b.Bytes()
}

// A length near the largest integer wrapped around when it was added to an offset,
// passed the bounds check and crashed the program.
func TestPDFHugeNumbersDoNotPanic(t *testing.T) {
	for _, n := range []string{"9223372036854775807", "9223372036854775000", "4294967300", "2147483647", "-1", "-9223372036854775808"} {
		for name, in := range map[string][]byte{
			"length":    pdfWithNumbers(n, "", "", "0"),
			"prev":      pdfWithNumbers("13", "/Prev "+n+"/XRefStm "+n, "", "0"),
			"startxref": pdfWithNumbers("13", "", n, "0"),
			"object":    pdfWithNumbers("13", "", "", n),
		} {
			if _, err := Clean(context.Background(), in, Options{}); err != nil && !errors.Is(err, ErrMalformed) {
				t.Errorf("%s %s: %v", name, n, err)
			}
		}
	}
}

func TestCleanTurnsAPanicIntoARefusal(t *testing.T) {
	panicsEscape = false
	defer func() { panicsEscape = true }()
	// A nil context makes the cleaner panic when it looks at the deadline.
	var none context.Context
	_, err := Clean(none, []byte("a{color:red}"), Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "internal error") {
		t.Fatalf("got %v, want a refusal", err)
	}
}

func TestPDFClamp(t *testing.T) {
	for in, want := range map[int64]int{-1 << 63: -1, -1: -1, 0: 0, 7: 7, 1<<31 - 1: 1<<31 - 1, 1 << 31: 1<<31 - 1, 1<<63 - 1: 1<<31 - 1} {
		if got := pdfClamp(in); got != want {
			t.Errorf("pdfClamp(%d) = %d, want %d", in, got, want)
		}
	}
	if got := readBE(bytes.Repeat([]byte{0xFF}, 8)); got != 1<<31-1 {
		t.Errorf("readBE = %d", got)
	}
}
