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
// cleaned CR3, that the kept values are still there, that the file keeps its
// size, and that the planted dates are zeroed.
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
	if res.Format != FormatCR3 {
		t.Errorf("format = %q, want %q", res.Format, FormatCR3)
	}
}

// TestCR3ByteAccounting checks that every non-zero byte of the output lies in a
// range that a decision claimed: a parsed and kept structure, kept picture
// data, or a zeroed and listed item. Nothing unreferenced survives.
func TestCR3ByteAccounting(t *testing.T) {
	in := cr3Generate()
	j := newJob(context.Background(), Options{}.withDefaults(), FormatCR3)
	s, err := cr3Run(j, in)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for i, b := range s.out {
		if b != 0 && !cr3Overlaps(s.claims, i, i+1) {
			t.Fatalf("non-zero byte %d (%#x) is not claimed by any decision", i, b)
		}
	}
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

// TestCR3KeptCountsMatchEntries checks the kept and dropped counts against the
// entries the generated file has: CMT1 keeps 3 and drops 3, CMT2 keeps 1 and
// drops 2, CMT3 keeps 2 and drops 3, CMT4 drops its 2 entries, and the two colour
// records keep 2 entries in all and drop 1.
func TestCR3KeptCountsMatchEntries(t *testing.T) {
	res, err := Clean(context.Background(), cr3Generate(), Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	kept := map[string]int{
		"CR3 CMT1 entries kept":                  3,
		"CR3 CMT2 Exif entries kept":             1,
		"CR3 CMT3 Canon maker note entries kept": 2,
		"CR3 CTMD colour record entries kept":    2,
	}
	for prefix, n := range kept {
		if got := findingCount(res.Report.Kept, prefix); got != n {
			t.Errorf("kept %q: got %d, want %d", prefix, got, n)
		}
	}
	if got := findingCount(res.Report.Kept, "CR3 CTMD nested maker-note block entries kept"); got != 1 {
		t.Errorf("nested block kept: got %d, want 1", got)
	}
	if got := findingCount(res.Report.Removed, "CR3 CTMD nested maker-note block entries not on the keep list dropped"); got != 1 {
		t.Errorf("nested block dropped: got %d, want 1", got)
	}
	for _, label := range []string{"CR3 Canon uuid child CNCV payload zeroed", "CR3 Canon uuid child XTRA payload zeroed"} {
		if got := findingCount(res.Report.Removed, label); got != 1 {
			t.Errorf("listed %q: got %d, want 1", label, got)
		}
	}
	dropped := map[string]int{
		"CR3 CMT1 entries not on the keep list dropped":          3,
		"CR3 CMT2 Exif entries not on the keep list dropped":     3,
		"CR3 CMT3 Canon maker note entries not on the keep list": 3,
		"CR3 CMT4 GPS entries not on the keep list dropped":      2,
		"CR3 CTMD colour record entries not on the keep list":    1,
	}
	for prefix, n := range dropped {
		if got := findingCount(res.Report.Removed, prefix); got != n {
			t.Errorf("dropped %q: got %d, want %d", prefix, got, n)
		}
	}
}

// findingCount returns the count of the first finding whose location starts
// with prefix, or -1 when there is none.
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
	copy(bigEndian[at+4:], "MM") // the TIFF block starts right after the box type
	_, err := Clean(context.Background(), bigEndian, Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "little-endian") {
		t.Fatalf("big-endian CMT2: want ErrUnsupported naming little-endian, got %v", err)
	}
}

// TestCR3RefusesUntestedModel checks that a body whose model is not on the
// tested list is refused.
func TestCR3RefusesUntestedModel(t *testing.T) {
	in := cr3Generate()
	at := bytes.Index(in, []byte("Canon EOS M200"))
	if at < 0 {
		t.Fatal("no model string")
	}
	copy(in[at:], "Canon EOS 7D  ") // same length, untested body
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "not in the list") {
		t.Fatalf("untested model: want ErrUnsupported naming the list, got %v", err)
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
	// The stsz type is at at; its body starts at at+4 with version and flags,
	// the constant sample size at +4 and the sample count at +8.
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
	at := bytes.Index(in, []byte("moov")) - 4 // the box header starts 4 bytes before its type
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

// cr3TIFFState runs the TIFF cleaner on one standalone block with the given allow list.
func cr3TIFFState(t *testing.T, block []byte, allow map[uint16]cr3Allow) (*cr3State, error) {
	t.Helper()
	j := newJob(context.Background(), Options{}.withDefaults(), FormatCR3)
	s := &cr3State{j: j, data: block, out: append([]byte(nil), block...)}
	err := s.tiff(cr3Box{body: 0, end: len(block)}, allow, KindStructure, "TEST TIFF")
	return s, err
}

// TestCR3KeepsNextIFDPointer checks that the next-IFD pointer moves with the
// compacted entries when a dropped entry sits before it: a Canon block can
// carry a pointer that the reader depends on.
func TestCR3KeepsNextIFDPointer(t *testing.T) {
	block := cr3TIFF([]cr3Field{
		{0x0001, 3, 1, []byte{7, 0}},
		{0x0002, 2, 0, []byte("DROPME\x00")},
	})
	// Two entries end at 8+2+24 = 34: the next-IFD pointer sits there.
	binary.LittleEndian.PutUint32(block[34:], 0x0000beef)
	s, err := cr3TIFFState(t, block, map[uint16]cr3Allow{0x0001: {3, 1}})
	if err != nil {
		t.Fatalf("tiff: %v", err)
	}
	if got := binary.LittleEndian.Uint32(s.out[22:]); got != 0x0000beef {
		t.Fatalf("next-IFD pointer = %#x after compaction, want 0xbeef", got)
	}
	s.account() // zeroes the bytes nothing claimed, including the dropped value
	if bytes.Contains(s.out, []byte("DROPME")) {
		t.Fatal("dropped entry value still present")
	}
}

// TestCR3RefusesValueInHeader checks that a kept value whose offset points into
// the TIFF header is refused, not copied or read in place.
func TestCR3RefusesValueInHeader(t *testing.T) {
	block := cr3TIFF([]cr3Field{{0x0001, 3, 3, []byte{1, 0, 2, 0, 3, 0}}})
	binary.LittleEndian.PutUint32(block[8+2+8:], 0)
	_, err := cr3TIFFState(t, block, map[uint16]cr3Allow{0x0001: {3, 3}})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "TIFF header") {
		t.Fatalf("value in header: want ErrMalformed naming the header, got %v", err)
	}
}

// TestCR3RefusesFifthTrack checks that a file with a fifth track is refused:
// only the tested four-track layout is cleaned.
func TestCR3RefusesFifthTrack(t *testing.T) {
	in := cr3Build([]cr3Sample{{"CRAW", []byte("\xff\x01\x00\x08fifthtrack")}})
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "four") {
		t.Fatalf("fifth track: want ErrUnsupported naming four tracks, got %v", err)
	}
}

// TestCR3RefusesTableOverTIFFHeader checks that an IFD whose entries hold another
// TIFF header is refused: clearing the old entry slots would destroy that block.
func TestCR3RefusesTableOverTIFFHeader(t *testing.T) {
	block := cr3TIFF([]cr3Field{
		{0x0001, 3, 1, []byte{1, 0}},
		{0x0002, 3, 1, []byte{2, 0}},
	})
	copy(block[8+2+12:], "II*\x00") // the second entry's bytes now read as a TIFF header
	_, err := cr3TIFFState(t, block, map[uint16]cr3Allow{0x0001: {3, 1}})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "TIFF header") {
		t.Fatalf("table over header: want ErrMalformed naming the header, got %v", err)
	}
}

// cr3PatchAfter overwrites bytes at a fixed offset after the first occurrence of
// a box type (the body starts 4 bytes after the type).
func cr3PatchAfter(t *testing.T, data []byte, typ string, at int, val []byte) []byte {
	t.Helper()
	i := bytes.Index(data, []byte(typ))
	if i < 0 {
		t.Fatalf("no %s box in the generated file", typ)
	}
	out := append([]byte(nil), data...)
	copy(out[i+4+at:], val)
	return out
}

// TestCR3RefusesCTBOOffsetOutsideFile checks that a CTBO offset that points past
// the end of the file is refused, not kept.
func TestCR3RefusesCTBOOffsetOutsideFile(t *testing.T) {
	in := cr3PatchAfter(t, cr3Generate(), "CTBO", 4+4, []byte("CANARY77"))
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "CTBO") {
		t.Fatalf("CTBO offset: want ErrMalformed naming CTBO, got %v", err)
	}
}

// TestCR3RefusesHandlerTypeCanary checks that an hdlr handler type that is not
// vide, soun or meta is refused.
func TestCR3RefusesHandlerTypeCanary(t *testing.T) {
	in := cr3PatchAfter(t, cr3Generate(), "hdlr", 8, []byte("CANA"))
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "handler") {
		t.Fatalf("handler type: want ErrMalformed naming the handler, got %v", err)
	}
}

// TestCR3RefusesTrackIDCanary checks that a tkhd track id that does not match the
// track's position is refused.
func TestCR3RefusesTrackIDCanary(t *testing.T) {
	in := cr3PatchAfter(t, cr3Generate(), "tkhd", 12, []byte{0x09, 0, 0, 0})
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "track") {
		t.Fatalf("track id: want ErrMalformed naming the track, got %v", err)
	}
}

// TestCR3RefusesTrackSizeCanary checks that a tkhd width holding text is refused.
func TestCR3RefusesTrackSizeCanary(t *testing.T) {
	in := cr3PatchAfter(t, cr3Generate(), "tkhd", 76, []byte("CANA"))
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "size") {
		t.Fatalf("track size: want ErrMalformed naming the size, got %v", err)
	}
}

// TestCR3RefusesCRAWHeaderCanary checks that a planted value in the shared CRAW
// visual header is refused, not kept.
func TestCR3RefusesCRAWHeaderCanary(t *testing.T) {
	data := cr3Generate()
	i := bytes.Index(data, []byte("CRAW"))
	if i < 0 {
		t.Fatal("no CRAW sample entry in the generated file")
	}
	out := append([]byte(nil), data...)
	copy(out[i+8:], []byte("CANARY77"))
	_, err := Clean(context.Background(), out, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "CRAW") {
		t.Fatalf("CRAW header: want ErrMalformed naming CRAW, got %v", err)
	}
}

// TestCR3RefusesCMP1Canary checks that a planted value in the CMP1 sensor box is
// refused, not kept.
func TestCR3RefusesCMP1Canary(t *testing.T) {
	in := cr3PatchAfter(t, cr3Generate(), "CMP1", 0, []byte("CANARY77"))
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "CMP1") {
		t.Fatalf("CMP1: want ErrMalformed naming CMP1, got %v", err)
	}
}

// TestCR3RefusesCMP1EnumAndSizeValues checks that a CMP1 sensor size above the
// limit, and an enum-like byte outside the tested values, are refused.
func TestCR3RefusesCMP1EnumAndSizeValues(t *testing.T) {
	cases := map[string]struct {
		at  int
		val []byte
	}{
		"size":  {10, []byte("CA")},
		"value": {25, []byte{0x99}},
	}
	for name, c := range cases {
		in := cr3PatchAfter(t, cr3Generate(), "CMP1", c.at, c.val)
		_, err := Clean(context.Background(), in, Options{})
		if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "CMP1") {
			t.Fatalf("CMP1 %s: want ErrMalformed naming CMP1, got %v", name, err)
		}
	}
}

// TestCR3ReplacesFixedBoxes checks that a planted value in a fixed box (ftyp,
// vmhd, dref, CCTP) is replaced by the tested bytes, not kept.
func TestCR3ReplacesFixedBoxes(t *testing.T) {
	// ftyp's major brand must stay "crx " or the file is not detected as CR3, so the
	// planted value goes into the compatible brand at offset 8.
	boxes := map[string]struct {
		typ   string
		at    int
		value []byte
	}{
		"ftyp": {"ftyp", 8, cr3FTYP},
		"vmhd": {"vmhd", 0, cr3VMHD},
		"dref": {"dref", 0, cr3DREF},
		"CCTP": {"CCTP", 0, cr3CCTP},
	}
	for name, b := range boxes {
		in := cr3PatchAfter(t, cr3Generate(), b.typ, b.at, []byte("CANARY77"))
		res, err := Clean(context.Background(), in, Options{})
		if err != nil {
			t.Fatalf("%s: clean failed: %v", name, err)
		}
		out := res.Data
		if bytes.Contains(out, []byte("CANARY77")) {
			t.Fatalf("%s: planted value survived", name)
		}
		if !bytes.Contains(out, b.value) {
			t.Fatalf("%s: tested bytes not written", name)
		}
	}
}

// TestCR3RefusesModelPastBlock checks that a model name whose value offset points
// past its TIFF block is refused, not read past the block.
func TestCR3RefusesModelPastBlock(t *testing.T) {
	in := cr3Generate()
	// IFD entry: tag 0x0110, type 2 (ASCII), count, then the value offset.
	at := bytes.Index(in, []byte("\x10\x01\x02\x00"))
	if at < 0 {
		t.Fatal("no model entry in the generated file")
	}
	binary.LittleEndian.PutUint32(in[at+8:], 0xfffff000)
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "model name") {
		t.Fatalf("model past block: want ErrMalformed naming the model, got %v", err)
	}
}

// TestCR3SameTIFFHeadersRefusesNewHeader checks that a result holding a TIFF header
// the input did not have is refused.
func TestCR3SameTIFFHeadersRefusesNewHeader(t *testing.T) {
	s := &cr3State{data: []byte("abcdefghijkl"), out: []byte("ab\x49\x49\x2a\x00ghijkl")}
	err := s.sameTIFFHeaders()
	if !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "TIFF header") {
		t.Fatalf("new header: want ErrMalformed naming the TIFF header, got %v", err)
	}
}

// TestCR3ZeroesNonPictureMakerElements checks that the listed CameraSettings and
// ShotInfo elements are zeroed, and that element 0 (the array length) and an
// unlisted element keep their values.
func TestCR3ZeroesNonPictureMakerElements(t *testing.T) {
	vals := make([]byte, 2*32)
	for i := 0; i < 32; i++ {
		vals[2*i] = 0x11
		vals[2*i+1] = 0x01
	}
	block := cr3TIFF([]cr3Field{{0x0004, 3, 32, vals}})
	j := newJob(context.Background(), Options{}.withDefaults(), FormatCR3)
	s := &cr3State{j: j, data: block, out: append([]byte(nil), block...)}
	if err := s.zeroMakerElements(cr3Box{typ: "CMT3", start: 0, body: 0, end: len(block)}); err != nil {
		t.Fatal(err)
	}
	elem := func(i int) []byte { return s.out[cr3ValOffset(t, block, 0x0004)+2*i:][:2] }
	for _, i := range []int{9, 12, 18, 27} {
		if got := elem(i); got[0] != 0 || got[1] != 0 {
			t.Fatalf("ShotInfo element %d kept: % x", i, got)
		}
	}
	if got := elem(0); got[0] != 0x11 {
		t.Fatalf("ShotInfo element 0 (array length) was changed: % x", got)
	}
	if got := elem(3); got[0] != 0x11 {
		t.Fatalf("ShotInfo element 3 (not listed) was changed: % x", got)
	}
}

// cr3ValOffset returns the offset of the out-of-line value of an entry in a block.
func cr3ValOffset(t *testing.T, block []byte, tag uint16) int {
	t.Helper()
	ents, _, err := cr3ReadIFD(block, 0, len(block))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.tag == tag {
			return int(e.val)
		}
	}
	t.Fatalf("no entry %#x", tag)
	return 0
}

// TestCR3ZeroesShotInfoInCleanedFile checks through Clean that the SequenceNumber
// element of the generated ShotInfo is gone from the output.
func TestCR3ZeroesShotInfoInCleanedFile(t *testing.T) {
	in := cr3Generate()
	if !bytes.Contains(in, []byte{0xef, 0xbe}) {
		t.Fatal("generated ShotInfo has no sequence number value")
	}
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(res.Data, []byte{0xef, 0xbe}) {
		t.Fatal("ShotInfo sequence number survived")
	}
}
