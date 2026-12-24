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

// The bytes "TAG" 128 bytes before the end of the last frame read as an ID3v1 tag once
// the bytes after that frame are gone (FuzzMP3 seed 1f1fc2bb70db7f00).
func TestMP3FrameThatReadsAsATagDropped(t *testing.T) {
	frame := mp3Frame(1)
	disguised := mp3Frame(1)
	copy(disguised[len(disguised)-128:], "TAGCANARY7731")
	in := append(append(append([]byte{}, frame...), disguised...), "junk!!"...)
	res := mustClean(t, in, Options{})
	if !bytes.Equal(res.Data, frame) || countKind(res.Report.Removed, KindTags) != 1 {
		t.Fatalf("output %d bytes, want the first frame of %d: %+v", len(res.Data), len(frame), res.Report)
	}
}
