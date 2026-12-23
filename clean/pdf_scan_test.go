package clean

import (
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"testing"
)

// TestPDFObjHeadersMatchesPattern compares the hand-written scan with the
// pattern it replaced, on random text built from the pieces that matter. A
// space separates the chunks, because the pattern alone misses a header that
// touches the end of the one before it.
func TestPDFObjHeadersMatchesPattern(t *testing.T) {
	want := regexp.MustCompile(`(?:^|[^0-9])([0-9]{1,10})[ \t\r\n\f\x00]+([0-9]{1,5})[ \t\r\n\f\x00]+obj`)
	parts := []string{"1", "0", "42", "12345", "123456", "12345678901", " ", "\n", "\x00", "\t \r", "obj", "obj ", "endobj ", "ob", "x", "-", "7 0 obj "}
	r := rand.New(rand.NewSource(1))
	hits := 0
	for i := 0; i < 50000; i++ {
		s := ""
		for n := r.Intn(12); n > 0; n-- {
			p := parts[r.Intn(len(parts))]
			if len(s) >= 3 && s[len(s)-3:] == "obj" {
				s += " "
			}
			s += p
		}
		var a, b []string
		for _, m := range want.FindAllStringSubmatchIndex(s, -1) {
			a = append(a, fmt.Sprint(m[2], m[3]))
		}
		pdfObjHeaders([]byte(s), func(start, end int) { b = append(b, fmt.Sprint(start, end)) })
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("%q: pattern %v, scan %v", s, a, b)
		}
		hits += len(a)
	}
	if hits < 1000 {
		t.Fatalf("only %d headers in the random text; the test proves too little", hits)
	}
}
