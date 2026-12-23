package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// testTrack describes one track for buildMP4Tracks. Each track's samples are
// written as one chunk in mdat, in the order of the tracks.
type testTrack struct {
	id           uint32
	handler      string
	entry        string
	entryPayload []byte
	samples      [][]byte
	// tref is a complete tref box for this track, or nil.
	tref []byte
}

// buildMP4Tracks writes a file with the given tracks and one mdat holding every
// track's samples. Chunk offsets are computed from a first pass, because the moov
// length does not depend on the offset values.
func buildMP4Tracks(tracks []testTrack) []byte {
	var data []byte
	starts := make([]int, len(tracks))
	for i, t := range tracks {
		starts[i] = len(data)
		for _, s := range t.samples {
			data = append(data, s...)
		}
	}
	ftyp := testBox("ftyp", []byte("isom"), beU32(0), []byte("isomiso2"))
	mvhd := testBox("mvhd", beU32(0, 1700000000, 1700000001, 1000, 3000), make([]byte, 80))
	build := func(base int) []byte {
		var traks []byte
		for i, t := range tracks {
			traks = append(traks, mkTestTrak(t, uint32(base+starts[i]))...)
		}
		return testBox("moov", mvhd, traks)
	}
	moovLen := len(build(0))
	mdatAt := len(ftyp) + moovLen + 8
	moov := build(mdatAt)
	if len(moov) != moovLen {
		panic("test fixture: moov length changed between passes")
	}
	mdat := testBox("mdat", data)
	return append(append(append([]byte(nil), ftyp...), moov...), mdat...)
}

// mkTestTrak writes one trak box whose only chunk starts at off.
func mkTestTrak(t testTrack, off uint32) []byte {
	tkhd := testBox("tkhd", beU32(0, 1700000000, 1700000001, t.id, 0, 3000), make([]byte, 60))
	mdhd := testBox("mdhd", beU32(0, 1700000000, 1700000001, 1000, 3000), []byte{0x55, 0xC4, 0, 0})
	hdlr := testBox("hdlr", beU32(0), []byte("mhlr"), []byte(t.handler), make([]byte, 12), []byte{0})
	media := testBox("vmhd", beU32(1), make([]byte, 8))
	dinf := testBox("dinf", testBox("dref", beU32(0, 1), testBox("url ", beU32(1))))
	sampleEntry := testBox(t.entry, append(make([]byte, 8), t.entryPayload...))
	stsd := testBox("stsd", beU32(0, 1), sampleEntry)
	stts := testBox("stts", beU32(0, 1, uint32(len(t.samples)), 1000))
	stsc := testBox("stsc", beU32(0, 1, 1, uint32(len(t.samples)), 1))
	sizes := []uint32{0, 0, uint32(len(t.samples))}
	for _, s := range t.samples {
		sizes = append(sizes, uint32(len(s)))
	}
	stsz := testBox("stsz", beU32(sizes...))
	stco := testBox("stco", beU32(0, 1, off))
	stbl := testBox("stbl", stsd, stts, stsc, stsz, stco)
	minf := testBox("minf", media, dinf, stbl)
	mdia := testBox("mdia", mdhd, hdlr, minf)
	if t.tref != nil {
		return testBox("trak", tkhd, t.tref, mdia)
	}
	return testBox("trak", tkhd, mdia)
}

// testTref builds a tref box with one reference of the given type to the given
// track ids.
func testTref(refType string, ids ...uint32) []byte {
	var payload []byte
	for _, id := range ids {
		payload = binary.BigEndian.AppendUint32(payload, id)
	}
	return testBox("tref", testBox(refType, payload))
}

// TestMP4ChapterTrackIsDroppedWithItsText is the regression test for the chapter
// leak: a QuickTime chapter track (handler text, referenced by tref/chap from the
// video track) kept its title text in mdat, and the report did not list it.
// A genuine tx3g subtitle track must stay and be reported as kept.
func TestMP4ChapterTrackIsDroppedWithItsText(t *testing.T) {
	chapterText := []byte("\x00\x12CANARY7731 Intro")
	subtitleText := []byte("\x00\x05hello")
	video := nalSample(0x65, 0x11, 36)
	file := buildMP4Tracks([]testTrack{
		{id: 1, handler: "vide", entry: "avc1", entryPayload: append(make([]byte, 70), avcCBox()...),
			samples: [][]byte{video}, tref: testTref("chap", 2)},
		{id: 2, handler: "text", entry: "text", entryPayload: make([]byte, 20),
			samples: [][]byte{chapterText}},
		{id: 3, handler: "sbtl", entry: "tx3g", entryPayload: make([]byte, 40),
			samples: [][]byte{subtitleText}},
	})
	res := mustClean(t, file, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("chapter title survived in the output")
	}
	if !bytes.Contains(res.Data, video) {
		t.Fatal("video samples lost")
	}
	if !bytes.Contains(res.Data, subtitleText) {
		t.Fatal("subtitle samples lost")
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Fatal("chapter track removal not reported")
	}
	if _, ok := findKind(res.Report.Kept, KindStructure); !ok {
		t.Fatal("subtitle track not listed under Kept")
	}
	// The video track's chap reference named the removed track; it must be gone.
	if bytes.Contains(res.Data, []byte("chap")) {
		t.Fatal("tref/chap still names the removed chapter track")
	}
	again := mustClean(t, res.Data, Options{})
	if !bytes.Equal(res.Data, again.Data) {
		t.Fatal("second clean changed the bytes")
	}
}

// TestMP4ChapterReferenceToMediaTrackIsRefused covers a crafted file whose chap
// reference names the video track itself (or any picture or sound track). Dropping
// it would lose the real picture or sound, so the file must be refused.
func TestMP4ChapterReferenceToMediaTrackIsRefused(t *testing.T) {
	file := buildMP4Tracks([]testTrack{
		{id: 1, handler: "vide", entry: "avc1", entryPayload: append(make([]byte, 70), avcCBox()...),
			samples: [][]byte{bytes.Repeat([]byte{0x11}, 40)}, tref: testTref("chap", 1)},
	})
	if _, err := Clean(context.Background(), file, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}
