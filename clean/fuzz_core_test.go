package clean

import (
	"bytes"
	"context"
	"testing"
)

// checkCanary checks that a text value planted in a seed does not survive
// cleaning unless the report lists something under Kept. It is a cheap check on
// top of checkTypedAndIdempotent: a removed text value must be gone from the
// output bytes, and a kept one must be listed.
func checkCanary(t *testing.T, data []byte, canary string) {
	t.Helper()
	res, err := Clean(context.Background(), data, Options{MaxDecompressedBytes: 1 << 20})
	if err != nil {
		return
	}
	if bytes.Contains(res.Data, []byte(canary)) && len(res.Report.Kept) == 0 {
		t.Fatalf("canary %q is in the output with nothing listed under Kept", canary)
	}
}

// coreSeedsAccepted cleans each seed and reports the seeds that are refused
// with a reason other than the expected typed error. Used by the seed tests.
func coreSeedsAccepted(t *testing.T, seeds [][]byte, want Format) {
	t.Helper()
	for i, s := range seeds {
		res, err := Clean(context.Background(), s, Options{MaxDecompressedBytes: 1 << 20})
		if err != nil {
			t.Errorf("seed %d refused: %v", i, err)
			continue
		}
		if res.Format != want {
			t.Errorf("seed %d detected as %v, want %v", i, res.Format, want)
		}
	}
}
