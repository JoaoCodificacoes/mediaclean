package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// aviChunkBytes builds one RIFF chunk with its pad byte.
func aviChunkBytes(id string, body []byte) []byte {
	out := append([]byte(id), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	out = append(out, body...)
	if len(body)&1 == 1 {
		out = append(out, 0)
	}
	return out
}

// aviListBytes builds a LIST chunk of the given type around children.
func aviListBytes(typ string, kids ...[]byte) []byte {
	body := []byte(typ)
	for _, k := range kids {
		body = append(body, k...)
	}
	return aviChunkBytes("LIST", body)
}

// aviFixture is a generated AVI file. frames holds the payloads in order and
// framePos the file offset of each frame's chunk header.
type aviFixture struct {
	file     []byte
	frames   [][]byte
	framePos []int
}

// aviMake builds an AVI file with idx1 offsets relative to the movi fourcc.
func aviMake(t testing.TB, canaryText string, frames int) aviFixture {
	t.Helper()
	return aviMakeIdx(t, canaryText, frames, false)
}

// aviMakeIdx is an independent AVI writer for tests. It places a canary in
// every metadata place the cleaner removes, including a non-zero JUNK chunk
// ahead of the frames so that removing it moves them. absolute selects absolute
// file offsets in idx1 instead of offsets from the movi fourcc.
func aviMakeIdx(t testing.TB, canaryText string, frames int, absolute bool) aviFixture {
	t.Helper()
	strh := make([]byte, 56)
	copy(strh, "vids")
	copy(strh[4:], "DIB ")
	strf := make([]byte, 40)
	binary.LittleEndian.PutUint32(strf[0:], 40) // BITMAPINFOHEADER size
	binary.LittleEndian.PutUint32(strf[0:], 40)

	strl := aviListBytes("strl", aviChunkBytes("strh", strh), aviChunkBytes("strf", strf),
		aviChunkBytes("strn", []byte("Stream "+canaryText+"\x00")),
		aviChunkBytes("strd", []byte("driver "+canaryText)))
	avih := make([]byte, 56)
	binary.LittleEndian.PutUint32(avih[16:], uint32(frames))
	binary.LittleEndian.PutUint32(avih[24:], 1)
	hdrl := aviListBytes("hdrl", aviChunkBytes("avih", avih), strl,
		aviChunkBytes("JUNK", bytes.Repeat([]byte(canaryText), 8)))
	info := aviListBytes("INFO", aviChunkBytes("INAM", []byte("Title "+canaryText+"\x00")),
		aviChunkBytes("ISFT", []byte("Writer "+canaryText+"\x00")))
	fx := aviFixture{}
	moviKids := [][]byte{aviChunkBytes("JUNK", []byte("pad "+canaryText))}
	kidLen := len(moviKids[0])
	for i := 0; i < frames; i++ {
		payload := bytes.Repeat([]byte{byte(i + 1)}, 100+i*7)
		fx.frames = append(fx.frames, payload)
		fx.framePos = append(fx.framePos, kidLen)
		c := aviChunkBytes("00dc", payload)
		moviKids = append(moviKids, c)
		kidLen += len(c)
	}
	moviKids = append(moviKids, aviChunkBytes("ISMP", []byte("2026-01-01")),
		aviChunkBytes("IDIT", []byte("Mon Jan 01 "+canaryText)))
	movi := aviListBytes("movi", moviKids...)
	head := append([]byte("AVI "), hdrl...)
	head = append(head, info...)
	moviPos := 8 + len(head) // file offset of the movi LIST header
	var idx []byte
	for i, payload := range fx.frames {
		off := fx.framePos[i] // relative to the first movi child
		if absolute {
			off = moviPos + 12 + fx.framePos[i]
		} else {
			off += 4 // from the movi fourcc: list header 8 minus fourcc 4
		}
		idx = append(idx, []byte("00dc")...)
		idx = binary.LittleEndian.AppendUint32(idx, 0x10)
		idx = binary.LittleEndian.AppendUint32(idx, uint32(off))
		idx = binary.LittleEndian.AppendUint32(idx, uint32(len(payload)))
	}
	body := append(head, movi...)
	body = append(body, aviChunkBytes("idx1", idx)...)
	body = append(body, aviChunkBytes("IDIT", []byte("tail "+canaryText))...)
	file := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	fx.file = append(file, body...)
	return fx
}

// TestAVIRemovesCanaryEverywhere checks that no canary survives in any of the
// metadata places the cleaner removes.
func TestAVIRemovesCanaryEverywhere(t *testing.T) {
	fx := aviMake(t, canary, 3)
	if !bytes.Contains(fx.file, []byte(canary)) {
		t.Fatal("fixture does not contain the canary")
	}
	res, err := Clean(context.Background(), fx.file, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if res.Format != FormatAVI {
		t.Fatalf("format = %v, want AVI", res.Format)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary survived")
	}
}

// aviIndexNames checks that every idx1 entry of a cleaned file names a chunk
// with its id, under the given offset convention, and returns the entry count.
func aviIndexNames(t *testing.T, data []byte, absolute bool) int {
	t.Helper()
	at := bytes.LastIndex(data, []byte("idx1"))
	size := int(binary.LittleEndian.Uint32(data[at+4:]))
	idx := data[at+8 : at+8+size]
	movi := bytes.Index(data, []byte("movi")) // the movi fourcc
	n := 0
	for k := 0; k+16 <= len(idx); k += 16 {
		off := int(binary.LittleEndian.Uint32(idx[k+8:]))
		pos := movi + off
		if absolute {
			pos = off
		}
		if pos < 0 || pos+4 > len(data) || string(data[pos:pos+4]) != string(idx[k:k+4]) {
			t.Fatalf("idx1 entry %d does not name a %s chunk", n, idx[k:k+4])
		}
		n++
	}
	return n
}

// TestAVIKeepsFramesAndIndexValid checks that every frame survives byte for
// byte and that every idx1 entry still names its frame, with offsets relative to
// movi and with absolute offsets.
func TestAVIKeepsFramesAndIndexValid(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		fx := aviMakeIdx(t, canary, 4, absolute)
		res, err := Clean(context.Background(), fx.file, Options{})
		if err != nil {
			t.Fatalf("absolute=%v: Clean: %v", absolute, err)
		}
		for _, f := range fx.frames {
			if !bytes.Contains(res.Data, f) {
				t.Fatalf("absolute=%v: a frame changed or was dropped", absolute)
			}
		}
		if n := aviIndexNames(t, res.Data, absolute); n != len(fx.frames) {
			t.Fatalf("absolute=%v: index has %d entries, want %d", absolute, n, len(fx.frames))
		}
	}
}

// TestAVICleanIsIdempotent checks Clean(Clean(x)) == Clean(x).
func TestAVICleanIsIdempotent(t *testing.T) {
	fx := aviMake(t, canary, 2)
	once, err := Clean(context.Background(), fx.file, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	twice, err := Clean(context.Background(), once.Data, Options{})
	if err != nil {
		t.Fatalf("second Clean: %v", err)
	}
	if !bytes.Equal(once.Data, twice.Data) {
		t.Fatal("second clean changed the file")
	}
}

// TestAVIRefusesTruncatedFile checks that a RIFF chunk claiming more data than
// the file holds is refused.
func TestAVIRefusesTruncatedFile(t *testing.T) {
	fx := aviMake(t, canary, 3)
	cut := fx.file[:len(fx.file)-40]
	_, err := Clean(context.Background(), cut, Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// aviFrameOf returns the payload of the first 00dc chunk of a cleaned file.
func aviFrameOf(t *testing.T, data []byte) []byte {
	t.Helper()
	at := bytes.Index(data, []byte("00dc"))
	if at < 0 {
		t.Fatal("no 00dc chunk")
	}
	size := int(binary.LittleEndian.Uint32(data[at+4:]))
	return data[at+8 : at+8+size]
}

// aviWithFrame builds a one-stream AVI whose stream has the given handler and
// whose only frame is frame.
func aviWithFrame(handler string, frame []byte) []byte {
	strh := make([]byte, 56)
	copy(strh, "vids")
	copy(strh[4:], handler)
	strf := make([]byte, 40)
	binary.LittleEndian.PutUint32(strf[0:], 40)
	copy(strf[16:], handler)
	strl := aviListBytes("strl", aviChunkBytes("strh", strh), aviChunkBytes("strf", strf))
	hdrl := aviListBytes("hdrl", strl)
	movi := aviListBytes("movi", aviChunkBytes("00dc", frame))
	body := append([]byte("AVI "), hdrl...)
	body = append(body, movi...)
	file := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	return append(file, body...)
}

// TestAVIRemovesMPEG4UserData checks that the user data of an MPEG-4 frame is
// removed and the frame's pictures are left as they were.
func TestAVIRemovesMPEG4UserData(t *testing.T) {
	frame := []byte{0, 0, 1, 0xB0, 1, 0, 0, 1, 0xB2, 'x', 0, 0, 1, 0xB6}
	res, err := Clean(context.Background(), aviWithFrame("XVID", frame), Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	want := []byte{0, 0, 1, 0xB0, 1, 0, 0, 1, 0xB6}
	if got := aviFrameOf(t, res.Data); !bytes.Equal(got, want) {
		t.Fatalf("frame = % x, want % x", got, want)
	}
}

// TestAVINeutralisesH264SEI checks that an SEI unit of an H.264 frame becomes
// filler of the same length, and that the picture NAL unit is untouched.
func TestAVINeutralisesH264SEI(t *testing.T) {
	frame := []byte{0, 0, 0, 1, 0x09, 0xF0, 0, 0, 0, 1, 0x06, 5, 1, 0xAA, 0x80, 0, 0, 0, 1, 0x65, 0x88}
	res, err := Clean(context.Background(), aviWithFrame("H264", frame), Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	want := []byte{0, 0, 0, 1, 0x09, 0xF0, 0, 0, 0, 1, 0x0C, 0xFF, 0xFF, 0xFF, 0x80, 0, 0, 0, 1, 0x65, 0x88}
	if got := aviFrameOf(t, res.Data); !bytes.Equal(got, want) {
		t.Fatalf("frame = % x, want % x", got, want)
	}
}

// TestAVIRefusesFrameWithoutStream checks that a data chunk for a stream number
// that has no strl list is malformed.
func TestAVIRefusesFrameWithoutStream(t *testing.T) {
	file := aviWithFrame("DIB ", []byte{1, 2, 3, 4})
	file = bytes.Replace(file, []byte("00dc"), []byte("09dc"), 1)
	_, err := Clean(context.Background(), file, Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// jpegSeg builds one JPEG segment: marker, length, body.
func jpegSeg(marker byte, body []byte) []byte {
	out := []byte{0xFF, marker}
	out = binary.BigEndian.AppendUint16(out, uint16(2+len(body)))
	return append(out, body...)
}

// TestAVIMJPEGFrameMetadataIsRemoved checks that a Motion JPEG frame keeps its
// AVI1 segment and loses its comment and Exif segments, and that its frame and
// scan are kept. The frame has no Huffman tables, as AVI frames often do not.
func TestAVIMJPEGFrameMetadataIsRemoved(t *testing.T) {
	avi1 := jpegSeg(0xE0, []byte("AVI1\x00\x01\x01\x00\x01\x00\x01\x00\x00"))
	frame := []byte{0xFF, 0xD8}
	frame = append(frame, avi1...)
	frame = append(frame, jpegSeg(0xFE, []byte("COM "+canary))...)
	frame = append(frame, jpegSeg(0xE1, append([]byte("Exif\x00\x00"), canary...))...)
	frame = append(frame, jpegSeg(0xC0, []byte{8, 0, 8, 0, 8, 1, 1, 0x11, 0})...)
	frame = append(frame, jpegSeg(0xDA, []byte{1, 1, 0, 0, 63, 0})...)
	frame = append(frame, 0x12, 0x34, 0xFF, 0xD9)
	res, err := Clean(context.Background(), aviWithFrame("MJPG", frame), Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	got := aviFrameOf(t, res.Data)
	if bytes.Contains(got, []byte(canary)) {
		t.Fatal("canary in a JPEG segment survived")
	}
	if !bytes.Contains(got, avi1) {
		t.Fatal("AVI1 segment was not kept")
	}
	if !bytes.Contains(got, []byte{0x12, 0x34}) {
		t.Fatal("scan data was not kept")
	}
}

// TestAVIHostileInputIsRefused checks that malformed nesting and sizes are
// refused with an error rather than a panic.
func TestAVIHostileInputIsRefused(t *testing.T) {
	cases := map[string][]byte{
		"empty":        {},
		"huge size":    append([]byte("RIFF\xff\xff\xff\x7fAVI "), make([]byte, 8)...),
		"list no type": append([]byte("RIFF\x08\x00\x00\x00AVI "), []byte("LIST\x00\x00\x00\x00")...),
		"bad index":    append([]byte("RIFF\x18\x00\x00\x00AVI "), []byte("idx1\x04\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")...),
	}
	for name, data := range cases {
		if _, err := Clean(context.Background(), data, Options{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// FuzzAVI checks that no input makes the cleaner panic, and that any output
// cleans to itself.
func FuzzAVI(f *testing.F) {
	f.Add(aviMake(f, canary, 2).file)
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Clean(context.Background(), data, Options{MaxEntries: 1 << 20})
		if err != nil {
			return
		}
		again, err := Clean(context.Background(), res.Data, Options{})
		if err != nil {
			t.Fatalf("cleaned output does not clean again: %v", err)
		}
		if !bytes.Equal(again.Data, res.Data) {
			t.Fatal("cleaning is not idempotent")
		}
	})
}

// aviWithStream builds a one-stream AVI with the given stream type, format and
// frame chunk id.
func aviWithStream(typ string, format []byte, lang uint16, id string, frame []byte) []byte {
	strh := make([]byte, 56)
	copy(strh, typ)
	binary.LittleEndian.PutUint16(strh[14:], lang)
	strl := aviListBytes("strl", aviChunkBytes("strh", strh), aviChunkBytes("strf", format))
	hdrl := aviListBytes("hdrl", strl)
	movi := aviListBytes("movi", aviChunkBytes(id, frame))
	body := append([]byte("AVI "), hdrl...)
	body = append(body, movi...)
	file := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	return append(file, body...)
}

// TestAVIAudioID3IsRefused checks that an ID3 tag at the start of an audio
// frame is refused rather than copied.
func TestAVIAudioID3IsRefused(t *testing.T) {
	pcm := []byte{1, 0, 2, 0, 0x44, 0xAC, 0, 0, 0x10, 0xB1, 2, 0, 4, 0, 16, 0}
	file := aviWithStream("auds", pcm, 0, "00wb", []byte("ID3\x03\x00\x00"+canary))
	if _, err := Clean(context.Background(), file, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestAVIStreamLanguageIsCleared checks that the stream language code is set to
// zero and reported.
func TestAVIStreamLanguageIsCleared(t *testing.T) {
	strf := make([]byte, 40)
	binary.LittleEndian.PutUint32(strf, 40)
	copy(strf[16:], "\x00\x00\x00\x00")
	file := aviWithStream("vids", strf, 0x0409, "00dc", []byte{1, 2, 3, 4})
	res, err := Clean(context.Background(), file, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	at := bytes.Index(res.Data, []byte("strh"))
	if lang := binary.LittleEndian.Uint16(res.Data[at+8+14:]); lang != 0 {
		t.Fatalf("language = %#x, want 0", lang)
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Error("language removal is not reported")
	}
}

// TestAVIOddChunkPadIsWrittenZero checks that the pad byte after an odd-sized
// frame is written as zero even when the input holds another value.
func TestAVIOddChunkPadIsWrittenZero(t *testing.T) {
	strf := make([]byte, 40)
	binary.LittleEndian.PutUint32(strf, 40)
	file := aviWithStream("vids", strf, 0, "00dc", []byte{1, 2, 3})
	at := bytes.Index(file, []byte("00dc"))
	file[at+8+3] = 0xAA // the pad byte of the 3-byte frame
	res, err := Clean(context.Background(), file, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	at = bytes.Index(res.Data, []byte("00dc"))
	if res.Data[at+8+3] != 0 {
		t.Fatalf("pad byte = %#x, want 0", res.Data[at+8+3])
	}
}

// TestAVIIndexSizesFollowFrameCleaning checks that an idx1 entry records the size
// of its frame after cleaning, not the size the frame had in the input.
func TestAVIIndexSizesFollowFrameCleaning(t *testing.T) {
	frame := []byte{0, 0, 1, 0xB0, 1, 0, 0, 1, 0xB2, 'x', 'y', 'z', 0, 0, 1, 0xB6, 0x12}
	strh := make([]byte, 56)
	copy(strh, "vids")
	copy(strh[4:], "XVID")
	strf := make([]byte, 40)
	binary.LittleEndian.PutUint32(strf, 40)
	copy(strf[16:], "XVID")
	strl := aviListBytes("strl", aviChunkBytes("strh", strh), aviChunkBytes("strf", strf))
	hdrl := aviListBytes("hdrl", strl)
	movi := aviListBytes("movi", aviChunkBytes("00dc", frame))
	idx := []byte("00dc")
	idx = binary.LittleEndian.AppendUint32(idx, 0x10)
	idx = binary.LittleEndian.AppendUint32(idx, 4) // from the movi fourcc
	idx = binary.LittleEndian.AppendUint32(idx, uint32(len(frame)))
	body := append([]byte("AVI "), hdrl...)
	body = append(body, movi...)
	body = append(body, aviChunkBytes("idx1", idx)...)
	file := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	file = append(file, body...)
	res, err := Clean(context.Background(), file, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	got := aviFrameOf(t, res.Data)
	at := bytes.LastIndex(res.Data, []byte("idx1"))
	size := binary.LittleEndian.Uint32(res.Data[at+8+12:])
	if int(size) != len(got) || len(got) == len(frame) {
		t.Fatalf("index size = %d, frame = %d bytes (input %d)", size, len(got), len(frame))
	}
	if n := aviIndexNames(t, res.Data, false); n != 1 {
		t.Fatalf("index entries = %d, want 1", n)
	}
}
