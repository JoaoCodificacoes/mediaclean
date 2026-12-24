package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// TestPlanPayloadBoundedExhaustive is a bounded check of planPayload, the step
// that moves kept chunks into a new media-data payload. It is not a proof for all
// files. The bounds: media data of up to 8 bytes, one or two spans, up to three
// chunks, every chunk offset and size that fits the range (overlap allowed,
// size zero allowed), and every chunk order. In each case the check requires:
//
//  1. planPayload fails with ErrMalformed exactly when some chunk is not wholly
//     inside one span;
//  2. otherwise the bytes at each chunk's new offset equal the input bytes of
//     that chunk, so no kept byte moves or changes;
//  3. the payload length equals the sum of the chunk sizes, so every output byte
//     belongs to a kept chunk (none are invented, none are left over).
//
// Each input byte is labelled with its own position, so a copy from the wrong
// place cannot pass by accident.
func TestPlanPayloadBoundedExhaustive(t *testing.T) {
	const maxMedia = 8
	spanSets := [][]span{
		{{off: 0, n: maxMedia}},
		{{off: 0, n: 4}, {off: 6, n: 2}},
	}
	input := make([]byte, 16)
	for i := range input {
		input[i] = byte(0x40 + i)
	}
	var options []chunkRef
	for off := uint64(0); off < 10; off++ {
		for size := uint64(0); size <= 9; size++ {
			options = append(options, chunkRef{off: off, size: size})
		}
	}
	cases := 0
	for _, mdats := range spanSets {
		for n := 0; n <= 3; n++ {
			enumerate(options, n, func(chunks []chunkRef) {
				cases++
				checkPlan(t, chunks, mdats, input)
			})
		}
	}
	if cases < 1000 {
		t.Fatalf("only %d cases ran", cases)
	}
	t.Logf("planPayload bounded check: %d layouts", cases)
}

// enumerate calls fn with every ordered list of n chunks drawn from options.
func enumerate(options []chunkRef, n int, fn func([]chunkRef)) {
	cur := make([]chunkRef, 0, n)
	var rec func()
	rec = func() {
		if len(cur) == n {
			fn(cur)
			return
		}
		for _, o := range options {
			cur = append(cur, o)
			rec()
			cur = cur[:len(cur)-1]
		}
	}
	rec()
}

// checkPlan applies the three properties to one layout.
func checkPlan(t *testing.T, chunks []chunkRef, mdats []span, input []byte) {
	t.Helper()
	// Property 1 is evaluated from the definition, not from planPayload.
	valid := true
	for _, c := range chunks {
		in := false
		for _, m := range mdats {
			if c.off >= m.off && c.off+c.size <= m.off+m.n {
				in = true
			}
		}
		if !in {
			valid = false
		}
	}
	rel, total, err := planPayload(newJob(context.Background(), Options{}.withDefaults(), FormatMP4), [][]chunkRef{chunks}, mdats)
	if !valid {
		if !errors.Is(err, ErrMalformed) {
			t.Fatalf("chunks %v in spans %v: err = %v, want ErrMalformed", chunks, mdats, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("chunks %v in spans %v: unexpected error %v", chunks, mdats, err)
	}
	// Property 3: payload length is exactly the sum of chunk sizes.
	var sum uint64
	for _, c := range chunks {
		sum += c.size
	}
	if total != sum {
		t.Fatalf("chunks %v: payload %d bytes, sum of sizes %d", chunks, total, sum)
	}
	// Build the new payload the way the cleaner does, from the input bytes.
	payload := make([]byte, total)
	for k, c := range chunks {
		copy(payload[rel[0][k]:], input[c.off:c.off+c.size])
	}
	// Property 2: every chunk's bytes are at its new offset, unchanged.
	for k, c := range chunks {
		got := payload[rel[0][k] : rel[0][k]+c.size]
		want := input[c.off : c.off+c.size]
		if !bytes.Equal(got, want) {
			t.Fatalf("chunks %v: chunk %d bytes moved or changed", chunks, k)
		}
	}
}
