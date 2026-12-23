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
	copy(strh[4:], "MJPG")
	strf := make([]byte, 40)
	binary.LittleEndian.PutUint32(strf[0:], 40)
	copy(strf[16:], "MJPG")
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

// TestAVIRefusesMPEG4UserData checks that an MPEG-4 user data start code in a
// frame of an MPEG-4 stream is refused, not removed.
func TestAVIRefusesMPEG4UserData(t *testing.T) {
	strh := make([]byte, 56)
	copy(strh, "vids")
	copy(strh[4:], "XVID")
	strf := make([]byte, 40)
	copy(strf[16:], "XVID")
	strl := aviListBytes("strl", aviChunkBytes("strh", strh), aviChunkBytes("strf", strf))
	hdrl := aviListBytes("hdrl", strl)
	frame := []byte{0, 0, 1, 0xB0, 1, 0, 0, 1, 0xB2, 'x', 0, 0, 1, 0xB6}
	movi := aviListBytes("movi", aviChunkBytes("00dc", frame))
	body := append([]byte("AVI "), hdrl...)
	body = append(body, movi...)
	file := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	file = append(file, body...)
	_, err := Clean(context.Background(), file, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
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

// TestAVIRefusesH264SEI checks that an H.264 frame carrying an SEI unit is
// refused, since SEI removal is not implemented for AVI frames.
func TestAVIRefusesH264SEI(t *testing.T) {
	strh := make([]byte, 56)
	copy(strh, "vids")
	copy(strh[4:], "H264")
	strf := make([]byte, 40)
	copy(strf[16:], "H264")
	strl := aviListBytes("strl", aviChunkBytes("strh", strh), aviChunkBytes("strf", strf))
	hdrl := aviListBytes("hdrl", strl)
	frame := []byte{0, 0, 0, 1, 0x09, 0xF0, 0, 0, 0, 1, 0x06, 5, 1, 0xAA, 0x80, 0, 0, 0, 1, 0x65, 0x88}
	movi := aviListBytes("movi", aviChunkBytes("00dc", frame))
	body := append([]byte("AVI "), hdrl...)
	body = append(body, movi...)
	file := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	file = append(file, body...)
	_, err := Clean(context.Background(), file, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}
