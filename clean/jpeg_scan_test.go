package clean

import (
	"math/rand"
	"testing"
)

// TestNextFFMatchesNaive checks the eight-byte skip against a byte loop over
// random data with several densities of 0xFF, from every start offset.
func TestNextFFMatchesNaive(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, density := range []int{0, 2, 16, 128, 256} {
		for round := 0; round < 20; round++ {
			data := make([]byte, 64+rng.Intn(200))
			for i := range data {
				if density > 0 && rng.Intn(256) < density {
					data[i] = 0xFF
				} else {
					data[i] = byte(rng.Intn(255))
				}
			}
			for start := 0; start <= len(data); start++ {
				want := start
				for want < len(data) && data[want] != 0xFF {
					want++
				}
				if got := nextFF(data, start); got != want {
					t.Fatalf("density %d start %d: nextFF = %d, want %d", density, start, got, want)
				}
			}
		}
	}
}
