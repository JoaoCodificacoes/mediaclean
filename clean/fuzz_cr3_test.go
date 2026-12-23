package clean

import (
	"testing"
)

// FuzzCR3 feeds arbitrary bytes to the Canon CR3 cleaner. A seed is a generated
// CR3; the fuzzer must never panic, and a cleaned output must clean again to
// the same bytes.
func FuzzCR3(f *testing.F) {
	f.Add(cr3Generate())
	f.Fuzz(func(t *testing.T, in []byte) {
		res, err := Clean(t.Context(), in, Options{})
		if err != nil {
			return
		}
		again, err := Clean(t.Context(), res.Data, Options{})
		if err != nil {
			t.Fatalf("cleaned file no longer cleans: %v", err)
		}
		if string(again.Data) != string(res.Data) {
			t.Fatal("second pass changed the cleaned file")
		}
	})
}
