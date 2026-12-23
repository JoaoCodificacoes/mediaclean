package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

// riffChunk builds a RIFF chunk with its little-endian length and the padding
// byte that odd-length bodies need.
func riffPart(id string, body []byte) []byte {
	out := append([]byte(id), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

// riffFile wraps chunks in a RIFF container of the given form type.
func riffContainer(form string, chunks ...[]byte) []byte {
	var body []byte
	body = append(body, form...)
	for _, c := range chunks {
		body = append(body, c...)
	}
	out := append([]byte("RIFF"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(body)))
	return append(out, body...)
}

func TestWAVRemovesInfoListKeepsSamples(t *testing.T) {
	fmtBody := make([]byte, 16)
	binary.LittleEndian.PutUint16(fmtBody[0:], 1)     // PCM
	binary.LittleEndian.PutUint16(fmtBody[2:], 1)     // mono
	binary.LittleEndian.PutUint32(fmtBody[4:], 8000)  // rate
	binary.LittleEndian.PutUint32(fmtBody[8:], 16000) // byte rate
	binary.LittleEndian.PutUint16(fmtBody[12:], 2)    // block align
	binary.LittleEndian.PutUint16(fmtBody[14:], 16)   // bits
	samples := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	info := append([]byte("INFO"), riffPart("IART", []byte("Jane Example\x00"))...)
	in := riffContainer("WAVE", riffPart("fmt ", fmtBody), riffPart("LIST", info), riffPart("data", samples))
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("Jane Example")) {
		t.Fatal("artist text survived in the LIST INFO chunk")
	}
	if !bytes.Contains(res.Data, samples) {
		t.Fatal("sample data changed")
	}
	if _, ok := findKind(res.Report.Removed, KindAuthor); !ok {
		t.Fatal("artist not reported as removed")
	}
	if int(binary.LittleEndian.Uint32(res.Data[4:8])) != len(res.Data)-8 {
		t.Fatal("RIFF size does not match the output")
	}
}

func TestWAVTruncatedChunkIsRefused(t *testing.T) {
	in := riffContainer("WAVE", riffPart("data", []byte{1, 2, 3, 4}))
	in = in[:len(in)-2]
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// aiffChunk builds a big-endian IFF chunk with the padding byte for odd bodies.
func iffPart(id string, body []byte) []byte {
	out := append([]byte(id), 0, 0, 0, 0)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func iffContainer(form string, chunks ...[]byte) []byte {
	body := []byte(form)
	for _, c := range chunks {
		body = append(body, c...)
	}
	out := append([]byte("FORM"), 0, 0, 0, 0)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(body)))
	return append(out, body...)
}

// aiffCommon is a 16-bit mono COMM chunk with the given compression type (AIFC
// only; AIFF has none) and a sample rate of 44100 Hz.
func aiffCommon(compression string) []byte {
	body := make([]byte, 18)
	binary.BigEndian.PutUint16(body[0:], 1)  // channels
	binary.BigEndian.PutUint32(body[2:], 4)  // frames
	binary.BigEndian.PutUint16(body[6:], 16) // sample size
	body[8], body[9] = 0x40, 0x0E            // 80-bit extended rate, exponent
	body[10], body[11] = 0xAC, 0x44          // mantissa top bits: 44100 Hz
	if compression != "" {
		body = append(body, compression...)
		body = append(body, 0) // pascal string name of length 0 plus pad
	}
	return iffPart("COMM", body)
}

func TestAIFFRemovesNameKeepsSound(t *testing.T) {
	sound := []byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}
	in := iffContainer("AIFF", aiffCommon(""), iffPart("NAME", []byte("Jane Example")), iffPart("SSND", sound))
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("Jane Example")) {
		t.Fatal("name survived")
	}
	if !bytes.Contains(res.Data, sound) {
		t.Fatal("sound data changed")
	}
}

func TestAIFCCompressionNotListedIsRefused(t *testing.T) {
	in := iffContainer("AIFC", aiffCommon("DWVW"), iffPart("SSND", make([]byte, 16)))
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// flacBlock is one FLAC metadata block header plus body. last sets the final
// block flag.
func flacMetaBlock(typ byte, last bool, body []byte) []byte {
	h := typ
	if last {
		h |= 0x80
	}
	out := []byte{h, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	return append(out, body...)
}

func TestFLACRemovesTagsKeepsFrames(t *testing.T) {
	streamInfo := make([]byte, 34)
	var comments []byte
	vendor := []byte("reference libFLAC")
	comments = binary.LittleEndian.AppendUint32(comments, uint32(len(vendor)))
	comments = append(comments, vendor...)
	comments = binary.LittleEndian.AppendUint32(comments, 1)
	tag := []byte("ARTIST=Jane Example")
	comments = binary.LittleEndian.AppendUint32(comments, uint32(len(tag)))
	comments = append(comments, tag...)
	frame := []byte{0xFF, 0xF8, 0x69, 0x18, 1, 2, 3, 4, 5, 6, 7, 8}
	in := append([]byte("fLaC"), flacMetaBlock(0, false, streamInfo)...)
	in = append(in, flacMetaBlock(4, true, comments)...)
	in = append(in, frame...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("Jane Example")) {
		t.Fatal("artist tag survived")
	}
	if !bytes.HasSuffix(res.Data, frame) {
		t.Fatal("audio frames changed")
	}
}

func TestFLACTruncatedMetadataIsRefused(t *testing.T) {
	if _, err := Clean(context.Background(), []byte("fLaC\x00\x00"), Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// mp3Frame returns one MPEG-1 Layer III frame at 128 kbit/s, 44.1 kHz, no
// padding: 417 bytes. The header is FF FB 90 00; the rest is filler.
func mp3Frame(fill byte) []byte {
	f := make([]byte, 417)
	copy(f, []byte{0xFF, 0xFB, 0x90, 0x00})
	for i := 4; i < len(f); i++ {
		f[i] = fill
	}
	return f
}

func TestMP3RemovesID3KeepsFrames(t *testing.T) {
	// ID3v2.3 tag with one TIT2 text frame. Frame size is a plain 32-bit size in v2.3.
	text := []byte("\x00secret title")
	frame := append([]byte("TIT2"), binary.BigEndian.AppendUint32(nil, uint32(len(text)))...)
	frame = append(frame, 0, 0)
	frame = append(frame, text...)
	size := len(frame)
	tag := []byte("ID3\x03\x00\x00")
	tag = append(tag, byte(size>>21), byte(size>>14), byte(size>>7), byte(size))
	tag = append(tag, frame...)
	var frames []byte
	for i := 0; i < 3; i++ {
		frames = append(frames, mp3Frame(byte(i+1))...)
	}
	in := append(tag, frames...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("secret title")) {
		t.Fatal("ID3 title survived")
	}
	if !bytes.Equal(res.Data, frames) {
		t.Fatalf("output is %d bytes, want the %d frame bytes unchanged", len(res.Data), len(frames))
	}
}

// TestMP3EncoderNameInFrameDataIsKeptAndReported: an encoder name inside an audio
// frame (LAME writes its version in the last frame) cannot be removed without
// parsing the frame, so the frame is kept and the name is listed under Kept.
func TestMP3EncoderNameInFrameDataIsKeptAndReported(t *testing.T) {
	var in []byte
	for i := 0; i < 3; i++ {
		in = append(in, mp3Frame(byte(i+1))...)
	}
	copy(in[417+100:], "LAME3.100")
	res := mustClean(t, in, Options{})
	if !bytes.Equal(res.Data, in) {
		t.Fatal("audio frames changed")
	}
	if _, ok := findKind(res.Report.Kept, KindEncoder); !ok {
		t.Fatal("encoder name inside a frame not listed under Kept")
	}
}

// TestFLACReportNamesRemovedTagText: with IncludeValues the removed Vorbis comment
// and vendor string are named in the report, not only counted.
func TestFLACReportNamesRemovedTagText(t *testing.T) {
	streamInfo := make([]byte, 34)
	var comments []byte
	vendor := []byte("reference libFLAC")
	comments = binary.LittleEndian.AppendUint32(comments, uint32(len(vendor)))
	comments = append(comments, vendor...)
	comments = binary.LittleEndian.AppendUint32(comments, 1)
	tag := []byte("ARTIST=Jane Example")
	comments = binary.LittleEndian.AppendUint32(comments, uint32(len(tag)))
	comments = append(comments, tag...)
	in := append([]byte("fLaC"), flacMetaBlock(0, false, streamInfo)...)
	in = append(in, flacMetaBlock(4, true, comments)...)
	in = append(in, []byte{0xFF, 0xF8, 0x69, 0x18, 1, 2, 3, 4, 5, 6, 7, 8}...)
	res := mustClean(t, in, Options{IncludeValues: true})
	named := func(kind Kind, want string) bool {
		for _, f := range res.Report.Removed {
			if f.Kind == kind && strings.Contains(f.Value, want) {
				return true
			}
		}
		return false
	}
	if !named(KindTags, "ARTIST=Jane Example") {
		t.Fatalf("removed tag not named in the report: %+v", res.Report.Removed)
	}
	if !named(KindSoftware, "reference libFLAC") {
		t.Fatalf("removed vendor string not named in the report: %+v", res.Report.Removed)
	}
}
