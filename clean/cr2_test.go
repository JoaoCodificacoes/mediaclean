package clean

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// cr2Table reads the IFD at off from a cleaned file and returns its tags.
func cr2Table(t *testing.T, data []byte, off int) []uint16 {
	t.Helper()
	n := int(binary.LittleEndian.Uint16(data[off:]))
	var tags []uint16
	for i := 0; i < n; i++ {
		tags = append(tags, binary.LittleEndian.Uint16(data[off+2+12*i:]))
	}
	return tags
}

// cr2Find returns the offset of the first IFD entry with tag in the table at off.
func cr2Find(data []byte, off int, tag uint16) int {
	n := int(binary.LittleEndian.Uint16(data[off:]))
	for i := 0; i < n; i++ {
		p := off + 2 + 12*i
		if binary.LittleEndian.Uint16(data[p:]) == tag {
			return int(binary.LittleEndian.Uint32(data[p+8:]))
		}
	}
	return -1
}

// findingText joins the removed and kept findings of a report for matching.
func findingText(res Result) string {
	var b strings.Builder
	for _, f := range res.Report.Removed {
		fmt.Fprintf(&b, "removed %s %d %s\n", f.Kind, f.Count, f.Location)
	}
	for _, f := range res.Report.Kept {
		fmt.Fprintf(&b, "kept %s %d %s\n", f.Kind, f.Count, f.Location)
	}
	return b.String()
}

func TestCR2GeneratedFileHasNoCanary(t *testing.T) {
	data, _ := cr2Generate()
	if !bytes.Contains(data, []byte(cr2Canary)) {
		t.Fatal("generated file has no canary; the test would prove nothing")
	}
	res := cr2Clean(t, data)
	if bytes.Contains(res.Data, []byte(cr2Canary)) {
		t.Fatalf("canary survived cleaning in %q", res.Data)
	}
}

func TestCR2KeepsMakeModelAndDecodingEntries(t *testing.T) {
	data, lay := cr2Generate()
	res := cr2Clean(t, data)
	out := res.Data
	if !bytes.Contains(out, []byte("Canon EOS 40D")) || !bytes.Contains(out, []byte("Canon\x00")) {
		t.Fatal("Make or Model was removed")
	}
	mn := cr2Find(out, lay.exif, 0x927c)
	if mn < 0 {
		t.Fatal("maker note pointer missing in cleaned Exif")
	}
	got := cr2Table(t, out, mn)
	want := []uint16{0x0001, 0x0004, 0x0010, 0x00e0, 0x4001}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("maker note tags = %#x, want %#x", got, want)
	}
}

func TestCR2ZeroesMakerNoteFieldsButKeepsLength(t *testing.T) {
	data, lay := cr2Generate()
	out := cr2Clean(t, data).Data
	cs := cr2Find(out, lay.maker, 0x0001)
	// CameraSettings is 6 shorts: the first (length) stays, the rest are zero.
	for i := 0; i < 6; i++ {
		v := binary.LittleEndian.Uint16(out[cs+2*i:])
		if i == 0 && v != 6 {
			t.Fatalf("CameraSettings length = %d, want 6", v)
		}
		if i > 0 && v != 0 {
			t.Fatalf("CameraSettings field %d = %d, want 0", i, v)
		}
	}
}

func TestCR2FindingsCountUnclaimedAndTrailing(t *testing.T) {
	data, _ := cr2Generate()
	res := cr2Clean(t, data)
	text := findingText(res)
	for _, want := range []string{"CR2 bytes no structure uses, zeroed", "CR2 bytes after the last structure", "fields zeroed"} {
		if !strings.Contains(text, want) {
			t.Fatalf("no finding %q in:\n%s", want, text)
		}
	}
	if bytes.Contains(res.Data, []byte("TAIL")) {
		t.Fatal("trailing bytes after the last structure were kept")
	}
}

func TestCR2CleanIsIdempotent(t *testing.T) {
	data, _ := cr2Generate()
	first := cr2Clean(t, data).Data
	second := cr2Clean(t, first)
	if !bytes.Equal(first, second.Data) {
		t.Fatal("second pass changed the file")
	}
	if strings.Contains(findingText(second), "CR2 bytes no structure") {
		t.Fatal("second pass still zeroed unclaimed bytes")
	}
}

// cr2Patch returns a copy of the generated file with a 32-bit value written at pos.
func cr2Patch(pos int, v uint32) []byte {
	data, _ := cr2Generate()
	binary.LittleEndian.PutUint32(data[pos:], v)
	return data
}

// cr2PatchCount writes a 32-bit count at the entry position+4.
func cr2PatchCount(entry int, v uint32) []byte {
	data, _ := cr2Generate()
	binary.LittleEndian.PutUint32(data[entry+4:], v)
	return data
}

func TestCR2HostileFiles(t *testing.T) {
	data, lay := cr2Generate()
	loop := append([]byte(nil), data...)
	binary.LittleEndian.PutUint32(loop[lay.ifd0Next:], uint32(lay.ifd0))
	huge := append([]byte(nil), data...)
	binary.LittleEndian.PutUint16(huge[lay.ifd0:], 0xffff)
	cases := map[string]struct {
		data []byte
		want error
	}{
		"IFD loop":          {loop, ErrMalformed},
		"huge IFD count":    {huge, ErrMalformed},
		"offset near 2^32":  {cr2Patch(lay.ifd0PreviewStrip+8, 0xfffffff0), ErrMalformed},
		"huge value count":  {cr2PatchCount(lay.maker+2, 0x7fffffff), ErrMalformed},
		"overlapping strip": {cr2Patch(lay.ifd0PreviewStrip+8, uint32(lay.ifd0)), ErrMalformed},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Clean(t.Context(), c.data, Options{})
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

// TestCR2FinishLargeFileIsBounded checks that the span sweep is not quadratic:
// 200000 live spans must finish well inside the bound, where a pairwise check
// would take hours.
func TestCR2FinishLargeFileIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("bounded-time check skipped in -short")
	}
	const n = 200000
	out := make([]byte, 2*n+10)
	live := make([]cr2Span, 0, n)
	for i := 0; i < n; i++ {
		live = append(live, cr2Span{from: 2 * i, to: 2*i + 1})
	}
	start := time.Now()
	res, err := cr2Finish(&job{}, out, live)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("cr2Finish: %v", err)
	}
	if len(res) != 2*n-1 {
		t.Fatalf("len = %d, want %d", len(res), 2*n-1)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("sweep took %v for %d spans; not bounded", elapsed, n)
	}
}
