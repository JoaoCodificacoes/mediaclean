package clean

import (
	"bytes"
	"context"
	"testing"
)

// An MPEG audio frame whose bytes at offset 257 happen to read a ustar marker
// used to be detected as TAR, because TAR was checked before the audio frame
// sync. The cleaned output of an MP3 with an ID3 tag has its frame at the start,
// so this is what the second pass saw (FuzzMP3 seed 16f6647eb735fe5f).
func TestMP3FrameNotMistakenForTAR(t *testing.T) {
	f := append(mp3Frame(0), mp3Frame(1)...)
	copy(f[257:], []byte("ustar\x0000"))
	res, err := Clean(context.Background(), f, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if res.Format != FormatMP3 {
		t.Fatalf("detected %v, want MP3", res.Format)
	}
	if !bytes.Equal(res.Data[:4], f[:4]) {
		t.Fatal("frame header changed")
	}
}

// A sample description with no entries has no codec to check. The cleaner used
// to accept it, write back a box with no entries, and refuse that output on the
// second pass (FuzzMP4 seed b758bc2a2e6b71e1). It is refused on the first pass.
func TestMP4ZeroSampleEntriesRefused(t *testing.T) {
	f := mfFile(mfSEI("x264 CANARY-MP4-SEI"), false)
	i := bytes.Index(f, []byte("stsd"))
	if i < 0 {
		t.Fatal("no stsd box in the seed")
	}
	// The entry count follows the box type and the version and flags: at i+8.
	copy(f[i+8:], []byte{0, 0, 0, 0})
	_, err := Clean(context.Background(), f, Options{})
	if err == nil {
		t.Fatal("zero sample entries accepted")
	}
}

// The bytes "TAG" 128 bytes before the end of an MP3 frame look like an ID3v1
// tag once the bytes after the last frame are gone. The cleaner used to cut the
// frame as if it were the tag, so the second pass found no audio (FuzzMP3 seed
// 1f1fc2bb70db7f00). A tag is only looked for after the last audio frame.
func TestMP3TagInsideFrameNotCut(t *testing.T) {
	frame := make([]byte, 523) // 160 kbit/s, layer III, with padding
	copy(frame, []byte{0xFF, 0xFB, 0xA3, 0x00})
	copy(frame[395:], "TAG")
	in := append(append([]byte{}, frame...), []byte("junk!!")...)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if len(res.Data) != len(frame) {
		t.Fatalf("output %d bytes, want the frame of %d", len(res.Data), len(frame))
	}
	if _, err := Clean(context.Background(), res.Data, Options{}); err != nil {
		t.Fatalf("second pass: %v", err)
	}
}
