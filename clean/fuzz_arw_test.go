package clean

import (
	"testing"
)

// FuzzARW feeds arbitrary bytes to the cleaner. A seed is a generated ARW; the
// fuzzer must never panic, and a cleaned output must be stable on a second pass.
func FuzzARW(f *testing.F) {
	data, _ := arwGenerate("DSC-HX95")
	f.Add(data)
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
