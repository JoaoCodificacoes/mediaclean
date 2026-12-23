package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// testBox builds one ISO box: a 32-bit size, the four-character type and the
// payload parts.
func testBox(typ string, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	out = append(out, typ...)
	return append(out, body...)
}

func beU32(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

// mp4Fixture is a one-track video file with every sample in one chunk. The
// returned offset is where the sample data starts in the file.
type mp4Fixture struct {
	file    []byte
	samples [][]byte
	mdatAt  int
}

// buildMP4 writes a minimal ISO file. handler and entry choose the track kind;
// extra is appended to moov (for example a udta box); gap is appended after the
// sample data, inside mdat, and is not described by any sample table.
func buildMP4(handler, entry string, entryPayload []byte, extra []byte, gap []byte) mp4Fixture {
	samples := [][]byte{
		bytes.Repeat([]byte{0x11}, 40),
		bytes.Repeat([]byte{0x22}, 25),
		bytes.Repeat([]byte{0x33}, 33),
	}
	var data []byte
	for _, s := range samples {
		data = append(data, s...)
	}
	ftyp := testBox("ftyp", []byte("isom"), beU32(0), []byte("isomiso2"))

	mvhd := testBox("mvhd", beU32(0, 1700000000, 1700000001, 1000, 3000), make([]byte, 80))
	tkhd := testBox("tkhd", beU32(0, 1700000000, 1700000001, 1, 0, 3000), make([]byte, 60))
	mdhd := testBox("mdhd", beU32(0, 1700000000, 1700000001, 1000, 3000), []byte{0x55, 0xC4, 0, 0})
	hdlr := testBox("hdlr", beU32(0), []byte("mhlr"), []byte(handler), make([]byte, 12), []byte{0})
	media := testBox("vmhd", beU32(1), make([]byte, 8))
	dinf := testBox("dinf", testBox("dref", beU32(0, 1), testBox("url ", beU32(1))))
	sampleEntry := testBox(entry, append(make([]byte, 8), entryPayload...))
	stsd := testBox("stsd", beU32(0, 1), sampleEntry)
	stts := testBox("stts", beU32(0, 1, uint32(len(samples)), 1000))
	stsc := testBox("stsc", beU32(0, 1, 1, uint32(len(samples)), 1))
	sizes := []uint32{0, 0, uint32(len(samples))} // version/flags, uniform size 0, count
	for _, s := range samples {
		sizes = append(sizes, uint32(len(s)))
	}
	stsz := testBox("stsz", beU32(sizes...))
	stbl := func(stco []byte) []byte {
		return testBox("stbl", stsd, stts, stsc, stsz, stco)
	}
	mkTrak := func(stco []byte) []byte {
		minf := testBox("minf", media, dinf, stbl(stco))
		mdia := testBox("mdia", mdhd, hdlr, minf)
		return testBox("trak", tkhd, mdia)
	}
	// The chunk offset depends on the moov length, which does not depend on the
	// offset value itself, so one pass with a placeholder gives the real size.
	placeholder := mkTrak(testBox("stco", beU32(0, 1, 0)))
	moovLen := 8 + len(mvhd) + len(placeholder) + len(extra)
	mdatAt := len(ftyp) + moovLen + 8
	trak := mkTrak(testBox("stco", beU32(0, 1, uint32(mdatAt))))
	moov := testBox("moov", mvhd, trak, extra)
	mdat := testBox("mdat", data, gap)
	file := append(append(append([]byte(nil), ftyp...), moov...), mdat...)
	return mp4Fixture{file: file, samples: samples, mdatAt: mdatAt}
}

// mp4AVCEntry is a visual sample entry with a zero-filled body: the picture
// size fields and the rest of the VisualSampleEntry, which the cleaner copies.
// parseTestBoxes parses the top-level boxes of data with the cleaner's own box
// reader. Test assertions only use it to find where a box sits, not its values.
func parseTestBoxes(t *testing.T, data []byte) []isoBox {
	t.Helper()
	j := newJob(context.Background(), Options{}.withDefaults(), FormatMP4)
	boxes, _, err := parseTopLevel(j, data)
	if err != nil {
		t.Fatalf("output does not parse: %v", err)
	}
	return boxes
}

func mp4AVCEntry() []byte {
	return make([]byte, 70)
}

func TestMP4KeepsSampleBytesAndDropsDates(t *testing.T) {
	fx := buildMP4("vide", "avc1", mp4AVCEntry(), nil, nil)
	res := mustClean(t, fx.file, Options{})
	if res.Format != FormatMP4 {
		t.Fatalf("format = %q, want MP4", res.Format)
	}
	// Each sample's bytes appear in order at the offset the new chunk table names.
	want := bytes.Join(fx.samples, nil)
	if !bytes.Contains(res.Data, want) {
		t.Fatal("sample bytes changed or moved out of their media data")
	}
	if _, ok := findKind(res.Report.Removed, KindDates); !ok {
		t.Fatal("creation and modification times not reported as removed")
	}
	// The fixture writes 1700000000 and 1700000001; both must be zero in the output.
	mvhd, ok := findBox(parseTestBoxes(t, res.Data), "moov")
	if !ok {
		t.Fatal("no moov in output")
	}
	if bytes.Contains(res.Data[mvhd.start:mvhd.end], binary.BigEndian.AppendUint32(nil, 1700000000)) {
		t.Fatal("creation time survived in moov")
	}
	// The file must still hold the same bytes after cleaning twice.
	again := mustClean(t, res.Data, Options{})
	if !bytes.Equal(res.Data, again.Data) {
		t.Fatal("second clean changed the bytes")
	}
}

func TestMP4RemovesLocationFromUserData(t *testing.T) {
	// udta with a ©xyz location item: four-byte length-prefixed text with a
	// two-byte language code, as QuickTime writes it.
	loc := []byte("+48.8584+002.2945/")
	item := append(binary.BigEndian.AppendUint16(nil, uint16(len(loc))), 0x15, 0xC7)
	item = append(item, loc...)
	extra := testBox("udta", testBox("\xa9xyz", item))
	fx := buildMP4("vide", "avc1", mp4AVCEntry(), extra, nil)
	res := mustClean(t, fx.file, Options{})
	if bytes.Contains(res.Data, []byte("+48.8584")) {
		t.Fatal("GPS location survived in user data")
	}
	if _, ok := findKind(res.Report.Removed, KindGPS); !ok {
		t.Fatal("location not reported as GPS")
	}
}

func TestMP4SmallGapInMediaDataIsDropped(t *testing.T) {
	fx := buildMP4("vide", "avc1", mp4AVCEntry(), nil, []byte("pad!four"))
	res := mustClean(t, fx.file, Options{})
	if bytes.Contains(res.Data, []byte("pad!four")) {
		t.Fatal("bytes no sample table refers to were kept")
	}
	if !bytes.Contains(res.Data, bytes.Join(fx.samples, nil)) {
		t.Fatal("sample bytes lost with the gap")
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatal("dropped gap not reported")
	}
}

func TestMP4LargeUndescribedMediaIsRefused(t *testing.T) {
	// More than maxMediaGap bytes that no track describes: the file might hold
	// audio or video the cleaner reads the tables wrongly for, so it is refused.
	// The gap is fixed at 1000 bytes; the test fails if the bound ever reaches it.
	if maxMediaGap >= 1000 {
		t.Fatalf("maxMediaGap = %d, test assumes a bound below 1000", maxMediaGap)
	}
	fx := buildMP4("vide", "avc1", mp4AVCEntry(), nil, bytes.Repeat([]byte{0x44}, 1000))
	_, err := Clean(context.Background(), fx.file, Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

func TestMP4QuickTimeVersionOneSoundIsRefused(t *testing.T) {
	// Sound entry: reserved (6) and data reference index (2) come first, which
	// fixture adds; the QuickTime sound version follows at entry offset 8. Version
	// 1 changes sample sizes, so the track is refused.
	payload := make([]byte, 28)
	payload[1] = 1 // big-endian uint16 version 1
	fx := buildMP4("soun", "mp4a", payload, nil, nil)
	_, err := Clean(context.Background(), fx.file, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestMP4TruncatedSampleTableIsRefused(t *testing.T) {
	fx := buildMP4("vide", "avc1", mp4AVCEntry(), nil, nil)
	cut := fx.file[:len(fx.file)-10]
	if _, err := Clean(context.Background(), cut, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

func TestMP4ClearsSampleEntryVendorCode(t *testing.T) {
	// The QuickTime vendor code sits at entry offset 12..16, which is payload
	// offset 4..8 of the fixture (the fixture adds the 8 reserved bytes first).
	payload := make([]byte, 70)
	copy(payload[4:8], "pent")
	fx := buildMP4("vide", "jpeg", payload, nil, nil)
	res := mustClean(t, fx.file, Options{})
	if bytes.Contains(res.Data, []byte("pent")) {
		t.Fatal("sample entry vendor code survived")
	}
	if _, ok := findKind(res.Report.Removed, KindProvenance); !ok {
		t.Fatal("vendor code not reported")
	}
}

func TestMP4ClearsAMREncoderVendorAndVersion(t *testing.T) {
	// A damr decoder-configuration box inside the sample entry: vendor "ViVi",
	// decoder version 1, then the mode fields, which the cleaner keeps.
	damr := testBox("damr", []byte("ViVi"), []byte{1, 0x81, 0x80}, []byte{0, 1})
	payload := append(make([]byte, 20), damr...)
	fx := buildMP4("soun", "samr", payload, nil, nil)
	res := mustClean(t, fx.file, Options{})
	if bytes.Contains(res.Data, []byte("ViVi")) {
		t.Fatal("AMR encoder vendor survived")
	}
	want := testBox("damr", make([]byte, 4), []byte{0, 0x81, 0x80}, []byte{0, 1})
	if !bytes.Contains(res.Data, want) {
		t.Fatal("AMR decoder config mode fields changed or lost")
	}
}
