package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

// TestCR3CleansCanaries checks that every planted text canary is gone from a
// cleaned CR3, that the colour record, the make and model and the raw image
// bytes are still there, and that the file keeps its size.
func TestCR3CleansCanaries(t *testing.T) {
	in := cr3Generate()
	for _, c := range cr3Canaries {
		if cr3Count(in, c) == 0 {
			t.Fatalf("generated CR3 lacks canary %q", c)
		}
	}
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if len(res.Data) != len(in) {
		t.Fatalf("size changed: %d -> %d", len(in), len(res.Data))
	}
	for _, c := range cr3Canaries {
		if n := cr3Count(res.Data, c); n != 0 {
			t.Errorf("canary %q still present %d times", c, n)
		}
	}
	for _, k := range cr3Kept {
		if cr3Count(res.Data, k) == 0 {
			t.Errorf("kept value %q was removed", k)
		}
	}
	for _, d := range cr3DateValues {
		if bytes.Contains(res.Data, d) {
			t.Errorf("date value % x still present", d)
		}
	}
	if n := cr3DeadEntries(t, res.Data, "CMT2"); n != 2 {
		t.Errorf("CMT2 dead entries = %d, want 2", n)
	}
	if n := cr3DeadEntries(t, res.Data, "CMT3"); n != 3 {
		t.Errorf("CMT3 dead entries = %d, want 3", n)
	}
	if res.Format != FormatCR3 {
		t.Errorf("format = %q, want %q", res.Format, FormatCR3)
	}
}

// cr3DateValues are the planted creation and modification times of mvhd, tkhd
// and mdhd. They must be zeroed in a cleaned CR3.
var cr3DateValues = [][]byte{
	{0x11, 0x11, 0x11, 0x11}, {0x22, 0x22, 0x22, 0x22},
	{0x33, 0x33, 0x33, 0x33}, {0x44, 0x44, 0x44, 0x44},
	{0x55, 0x55, 0x55, 0x55}, {0x66, 0x66, 0x66, 0x66},
}

// cr3DeadEntries returns how many IFD0 entries of the named CMT block of a
// cleaned CR3 are dead (tag 0xfffe).
func cr3DeadEntries(t *testing.T, data []byte, name string) int {
	t.Helper()
	top, err := cr3Boxes(data, 0, len(data))
	if err != nil {
		t.Fatalf("boxes: %v", err)
	}
	moov, ok := cr3Find(top, "moov")
	if !ok {
		t.Fatal("no moov")
	}
	kids, err := cr3Boxes(data, moov.childStart, moov.end)
	if err != nil {
		t.Fatalf("moov children: %v", err)
	}
	for _, u := range kids {
		if u.typ != "uuid" || u.uuid != cr3UUIDCMT {
			continue
		}
		blocks, err := cr3Boxes(data, u.childStart, u.end)
		if err != nil {
			t.Fatalf("canon block: %v", err)
		}
		for _, b := range blocks {
			if b.typ != name {
				continue
			}
			ents, err := cr3TIFFEntries(data, b)
			if err != nil {
				t.Fatalf("%s entries: %v", name, err)
			}
			n := 0
			for _, e := range ents {
				if e.tag == cr3DeadTag {
					n++
				}
			}
			return n
		}
	}
	t.Fatalf("no %s block", name)
	return 0
}

// TestCR3RawTracksUnchanged checks that the raw image tracks (CRAW) are copied
// byte for byte: only metadata around them is changed.
func TestCR3RawTracksUnchanged(t *testing.T) {
	in := cr3Generate()
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	raw := []byte("\xff\x01\x00\x08RAWPIXELCANARY")
	if !bytes.Contains(res.Data, raw) || !bytes.Contains(in, raw) {
		t.Fatal("raw track bytes missing from input or output")
	}
	if bytes.Index(res.Data, raw) != bytes.Index(in, raw) {
		t.Fatal("raw track moved")
	}
}

// TestCR3KeptCountsMatchEntries checks that the kept and removed counts in the
// report match the entries the generated file has: CMT2 keeps 1 entry and
// removes 2, CMT3 keeps 2 and removes 3, CTMD keeps 2 records and zeroes 1.
func TestCR3KeptCountsMatchEntries(t *testing.T) {
	res, err := Clean(context.Background(), cr3Generate(), Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	want := map[string]int{
		"CR3 CMT2 Exif tags kept":             1,
		"CR3 CMT3 Canon maker note tags kept": 2,
		"CR3 CTMD colour and picture records": 2,
	}
	for prefix, n := range want {
		if got := findingCount(res.Report.Kept, prefix); got != n {
			t.Errorf("kept %q: got %d, want %d", prefix, got, n)
		}
	}
	if got := findingCount(res.Report.Removed, "CR3 CMT2 Exif tags not on the keep list"); got != 2 {
		t.Errorf("removed CMT2 tags: got %d, want 2", got)
	}
	if got := findingCount(res.Report.Removed, "CR3 CMT3 Canon maker note tags not on the keep list"); got != 3 {
		t.Errorf("removed CMT3 tags: got %d, want 3", got)
	}
	if got := findingCount(res.Report.Removed, "CR3 CTMD timed-metadata"); got != 1 {
		t.Errorf("zeroed CTMD records: got %d, want 1", got)
	}
}

// findingCount returns the count of the first finding whose location starts with prefix.
func findingCount(fs []Finding, prefix string) int {
	for _, f := range fs {
		if strings.HasPrefix(f.Location, prefix) {
			return f.Count
		}
	}
	return -1
}

// TestCR3RefusesBigEndianBlock checks that a big-endian CMT block, which the
// LibRaw gate did not test, is refused rather than cleaned by guesswork.
func TestCR3RefusesBigEndianBlock(t *testing.T) {
	in := cr3Generate()
	at := bytes.Index(in, []byte("CMT2"))
	if at < 0 {
		t.Fatal("no CMT2 block")
	}
	bigEndian := append([]byte(nil), in...)
	// The TIFF block starts after the CMT2 type: flip II to MM.
	copy(bigEndian[at+4:], "MM")
	_, err := Clean(context.Background(), bigEndian, Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "little-endian") {
		t.Fatalf("big-endian CMT2: want ErrUnsupported naming little-endian, got %v", err)
	}
}

// TestCR3RefusesUnknownSampleLayout checks that a track with two samples is
// refused: only the tested one-sample layout is cleaned.
func TestCR3RefusesUnknownSampleLayout(t *testing.T) {
	in := cr3Generate()
	at := bytes.Index(in, []byte("stsz"))
	if at < 0 {
		t.Fatal("no stsz box")
	}
	// The stsz type is at at; its body starts at at+4 with version/flags, the
	// constant sample size at +4 and the count at +8.
	binary.BigEndian.PutUint32(in[at+4+8:], 2)
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "one sample") {
		t.Fatalf("two-sample track: want ErrUnsupported naming one sample, got %v", err)
	}
}

// TestCR3RefusesBoxPastEnd checks that a box whose size runs past its parent is
// refused, not read past the end.
func TestCR3RefusesBoxPastEnd(t *testing.T) {
	in := cr3Generate()
	at := bytes.Index(in, []byte("moov")) - 4 // the moov box header starts 4 bytes before its type
	binary.BigEndian.PutUint32(in[at:], 0x7fffffff)
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "past its parent") {
		t.Fatalf("oversize moov: want ErrMalformed naming its parent, got %v", err)
	}
}

// TestCR3Idempotent checks that a cleaned CR3 cleans again to the same bytes.
func TestCR3Idempotent(t *testing.T) {
	first, err := Clean(context.Background(), cr3Generate(), Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	second, err := Clean(context.Background(), first.Data, Options{})
	if err != nil {
		t.Fatalf("second clean: %v", err)
	}
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("second pass changed the cleaned file")
	}
}

// TestCR3WalkDepthBounded checks that a box chain nested deeper than the
// bound is refused with ErrLimit rather than followed without end.
func TestCR3WalkDepthBounded(t *testing.T) {
	inner := cr3Mk("free", nil)
	for i := 0; i < cr3MaxDepth+2; i++ {
		inner = cr3UUIDBox(cr3UUIDXMP, inner)
	}
	data := cr3Mk("moov", inner)
	err := cr3Walk(data, 8, len(data), 0, func(cr3Box) error { return nil })
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("deep nesting: want ErrLimit, got %v", err)
	}
}
