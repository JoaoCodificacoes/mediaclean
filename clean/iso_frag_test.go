package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// buildFragmented writes a one-track fragmented file. The fragment's tfhd sets
// default-base-is-moof, or, when absBase is true, an absolute base offset that
// is the moof's position in the file. The traf holds a udta box and the moof a
// uuid box, both with a canary, which the cleaner must remove. The sample is one
// 30-byte run in mdat.
func buildFragmented(absBase bool) (file []byte, sample []byte) {
	sample = bytes.Repeat([]byte{0x5A}, 30)
	ftyp := testBox("ftyp", []byte("iso5"), beU32(0), []byte("iso5iso6"))
	trex := testBox("trex", beU32(0, 1, 1, 0, 0, 0))
	mvhd := testBox("mvhd", beU32(0, 0, 0, 1000, 0), make([]byte, 80))
	tkhd := testBox("tkhd", beU32(0, 0, 0, 1, 0, 0), make([]byte, 60))
	mdhd := testBox("mdhd", beU32(0, 0, 0, 1000, 0), []byte{0x55, 0xC4, 0, 0})
	hdlr := testBox("hdlr", beU32(0), []byte("mhlr"), []byte("vide"), make([]byte, 12), []byte{0})
	stsd := testBox("stsd", beU32(0, 1), testBox("avc1", make([]byte, 78), avcCBox()))
	stbl := testBox("stbl", stsd, testBox("stts", beU32(0, 0)), testBox("stsc", beU32(0, 0)),
		testBox("stsz", beU32(0, 0, 0)), testBox("stco", beU32(0, 0)))
	minf := testBox("minf", testBox("vmhd", beU32(1), make([]byte, 8)), stbl)
	trak := testBox("trak", tkhd, testBox("mdia", mdhd, hdlr, minf))
	// A moov udta with a canary: removing it shortens the moov, so the moof and
	// the samples move, and an absolute base must be rewritten to follow them.
	moovUDTA := testBox("udta", testBox("\xa9nam", []byte("CANARY7731 moov")))
	moov := testBox("moov", mvhd, trak, testBox("mvex", trex), moovUDTA)
	moofStart := len(ftyp) + len(moov)

	build := func(dataOffset uint32) []byte {
		var base []byte
		flags := uint32(0x020000)
		if absBase {
			flags = 0x000001 | 0x020000
			base = binary.BigEndian.AppendUint64(nil, uint64(moofStart))
		}
		tfhd := testBox("tfhd", beU32(flags, 1), base)
		if absBase {
			// The base is the moof's absolute position; trun offsets are from it.
			dataOffset = uint32(moofStart) + dataOffset - uint32(moofStart)
		}
		trun := testBox("trun", beU32(0x000001, 1, dataOffset))
		traf := testBox("traf", tfhd, testBox("tfdt", beU32(0, 0)), trun, testBox("udta", testBox("\xa9ART", []byte("CANARY7731"))))
		return testBox("moof", testBox("mfhd", beU32(0, 1)), traf, testBox("uuid", make([]byte, 16), []byte("CANARY7731")))
	}
	moofLen := len(build(0))
	// The sample follows the moof and an 8-byte mdat header. Its offset from the
	// moof start (default base) or from the absolute base is that distance.
	off := uint32(moofLen + 8)
	moof := build(off)
	mdat := testBox("mdat", sample)
	file = append(append(append(append([]byte(nil), ftyp...), moov...), moof...), mdat...)
	return file, sample
}

// TestFragmentedMP4IsCleanedAndOffsetsStayValid: the fragment's udta and uuid
// (canaries) are removed, the sample bytes are kept, and the trun data offset in
// the output still points at the sample from the moof start.
func TestFragmentedMP4IsCleanedAndOffsetsStayValid(t *testing.T) {
	file, sample := buildFragmented(false)
	res := mustClean(t, file, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("canary inside a fragment survived")
	}
	s := bytes.Index(res.Data, sample)
	if s < 0 {
		t.Fatal("sample bytes lost")
	}
	moofAt := bytes.Index(res.Data, []byte("moof")) - 4
	trunAt := bytes.Index(res.Data, []byte("trun")) - 4
	got := binary.BigEndian.Uint32(res.Data[trunAt+16:])
	if int(got) != s-moofAt {
		t.Fatalf("trun data offset = %d, sample is at %d from the moof", got, s-moofAt)
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatal("removed fragment children not reported")
	}
	if !bytes.Equal(res.Data, mustClean(t, res.Data, Options{}).Data) {
		t.Fatal("second clean changed the bytes")
	}
}

// TestFragmentedMP4AbsoluteBaseIsCleaned: with an absolute base offset in tfhd,
// the base is rewritten to the new position of the moof and the sample is still
// found at it.
func TestFragmentedMP4AbsoluteBaseIsCleaned(t *testing.T) {
	file, sample := buildFragmented(true)
	res := mustClean(t, file, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("canary inside a fragment survived")
	}
	s := bytes.Index(res.Data, sample)
	if s < 0 {
		t.Fatal("sample bytes lost")
	}
	tfhdAt := bytes.Index(res.Data, []byte("tfhd")) - 4
	base := binary.BigEndian.Uint64(res.Data[tfhdAt+16:])
	trunAt := bytes.Index(res.Data, []byte("trun")) - 4
	rel := binary.BigEndian.Uint32(res.Data[trunAt+16:])
	if int(base)+int(rel) != s {
		t.Fatalf("absolute base %d + offset %d != sample at %d", base, rel, s)
	}
}

// TestFragmentedUnknownTopLevelBoxIsReported: a top-level box that the cleaner
// does not keep is removed, and the report says so.
func TestFragmentedUnknownTopLevelBoxIsReported(t *testing.T) {
	file, _ := buildFragmented(false)
	moovEnd := bytes.Index(file, []byte("moof")) - 4
	extra := testBox("emsg", []byte("CANARY7731 event"))
	file = append(append(append([]byte(nil), file[:moovEnd]...), extra...), file[moovEnd:]...)
	res := mustClean(t, file, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731 event")) {
		t.Fatal("event message survived")
	}
	if !hasLocation(res.Report.Removed, "top-level emsg box") {
		t.Fatalf("removed top-level box not reported by its location: %+v", res.Report.Removed)
	}
}

// TestFragmentedRelativeBaseIsRefused: a fragment whose offsets are relative to
// the previous fragment (neither default-base-is-moof nor an absolute base) is
// refused, as before, because the cleaner cannot place its data.
func TestFragmentedRelativeBaseIsRefused(t *testing.T) {
	file, _ := buildFragmented(false)
	i := bytes.Index(file, []byte("tfhd")) + 4
	file[i] = 0
	file[i+1] = 0
	file[i+2] = 0
	file[i+3] = 0
	_, err := Clean(context.Background(), file, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// hasLocation reports whether a finding with exactly this location is in list.
func hasLocation(list []Finding, location string) bool {
	for _, f := range list {
		if f.Location == location {
			return true
		}
	}
	return false
}
