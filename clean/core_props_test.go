package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"
)

// The tests in this file check which values are kept for playback and which
// are identity text. Each one fails before the fix it names.

func mustCleanCore(t *testing.T, data []byte) Result {
	t.Helper()
	res, err := Clean(context.Background(), data, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	return res
}

// AIFF MARK names are text; the marker ids and positions are what INST loops use.
// Before the fix the names were kept and not listed.
func TestAIFFMarkerNamesRemovedIdsKept(t *testing.T) {
	res := mustCleanCore(t, afSeeds()[1])
	if bytes.Contains(res.Data, []byte("CANARY-AIFF-MARK")) {
		t.Fatal("MARK name kept in output")
	}
	want := iffPart("MARK", append([]byte{0, 2}, append(afMarker(1, 0, ""), afMarker(2, 2, "")...)...))
	if !bytes.Contains(res.Data, want) {
		t.Fatal("MARK ids and positions not kept with empty names")
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Fatal("marker names not listed under Removed")
	}
}

// The MP4 handler name is a display string. Before the fix it was kept inside
// the hdlr box and not listed.
func TestMP4HandlerNameRemoved(t *testing.T) {
	res := mustCleanCore(t, mfSeeds()[0])
	if bytes.Contains(res.Data, []byte("CANARY-MP4-HANDLER")) {
		t.Fatal("handler name kept in output")
	}
	if !bytes.Contains(res.Data, []byte("vide")) {
		t.Fatal("handler type removed")
	}
}

// The track role (kind) and the display aperture (tapt) change how a player picks
// and sizes a track. Before the fix udta was dropped whole and tapt was removed as
// an unknown child.
func TestMP4KindAndAperturePlaybackKept(t *testing.T) {
	res := mustCleanCore(t, mfSeeds()[1])
	kind := mfFull("kind", 0, 0, []byte("urn:mpeg:dash:role:2011\x00main\x00"))
	tapt := mfBox("tapt", mfFull("clef", 0, 0, mfU32(1<<16, 0)), mfFull("prof", 0, 0, mfU32(1<<16, 0)), mfFull("enof", 0, 0, mfU32(1<<16, 0)))
	if !bytes.Contains(res.Data, kind) {
		t.Error("track role (kind) box removed")
	}
	if !bytes.Contains(res.Data, tapt) {
		t.Error("track aperture (tapt) box removed")
	}
	if bytes.Contains(res.Data, []byte("CANARY-MP4-NAME")) {
		t.Error("track name kept")
	}
}

// chna is the BWF channel allocation that maps tracks to channels. It holds track
// references, not identity. Before the fix it was removed as an unknown chunk.
func TestWAVChnaKept(t *testing.T) {
	res := mustCleanCore(t, wvSeeds()[5])
	want := riffPart("chna", []byte{2, 0, 1, 0, 1, 0, 0, 0})
	if !bytes.Contains(res.Data, want) {
		t.Fatal("chna removed")
	}
}

// A GIF ICC application extension carries a colour profile, which decides colour.
// Before the fix it was removed as an unknown application extension.
func TestGIFICCProfileKept(t *testing.T) {
	var parts [][]byte
	profile := testICC("GIF-ICC")
	for len(profile) > 0 {
		n := min(255, len(profile))
		parts = append(parts, profile[:n])
		profile = profile[n:]
	}
	gif := []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00")
	gif = append(gif, make([]byte, 6)...)
	gif = append(gif, gfApp("ICCRGBG1012", parts...)...)
	gif = append(gif, 0x2C, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2)
	gif = append(gif, gfSub([]byte{0x44, 0x01})...)
	gif = append(gif, 0x3B)
	res := mustCleanCore(t, gif)
	if !bytes.Contains(res.Data, []byte("ICCRGBG1012")) {
		t.Fatal("GIF colour profile extension removed")
	}
	if _, ok := findKind(res.Report.Kept, KindColorProfile); !ok {
		t.Fatal("GIF colour profile not reported as kept")
	}
}

// A byte pair that is not a JPEG marker (here FF 78) used to be kept verbatim
// by handleSegment's default branch, so text in its body survived with nothing
// listed. The fuzzer found it (FuzzJPEG seed 44efbff936715f00).
func TestJPEGUnknownMarkerSegmentRemoved(t *testing.T) {
	seed := append([]byte{0xFF, 0xD8}, 0xFF, 0x78, 0x00, 0x15)
	seed = append(seed, []byte("CANARY-JPEG-UNKNOWN")...)
	seed = append(seed, jfSeeds()[0][2:]...)
	res := mustCleanCore(t, seed)
	if bytes.Contains(res.Data, []byte("CANARY-JPEG-UNKNOWN")) {
		t.Fatal("unknown marker segment kept verbatim")
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatal("unknown marker segment not listed under Removed")
	}
}

// Decoding segments are kept as they are, so they must be listed as kept. The
// fuzzer found a DAC segment (FF CC) that was copied with nothing listed
// (FuzzJPEG seed 4d55c2958fc8a54b).
func TestJPEGDecodingSegmentsListedAsKept(t *testing.T) {
	seed := append([]byte{0xFF, 0xD8}, 0xFF, 0xCC, 0x00, 0x04, 0x00, 0x00)
	seed = append(seed, jfSeeds()[0][2:]...)
	res := mustCleanCore(t, seed)
	for _, f := range res.Report.Kept {
		if strings.Contains(f.Location, "decoding table") {
			return
		}
	}
	t.Fatal("kept decoding segment not listed under Kept")
}

// A graphic control extension has a 4-byte body that the decoder reads (disposal,
// delay and transparent index). Extra bytes in the block used to be copied with
// nothing listed (FuzzGIF seed fe01228ceef2d444).
func TestGIFGraphicControlExtraBytesRemoved(t *testing.T) {
	gif := []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00")
	gif = append(gif, make([]byte, 6)...)
	gif = append(gif, 0x21, 0xF9, 0x0B)
	gif = append(gif, []byte("ICCRGBG1012")...)
	gif = append(gif, 0x0E)
	gif = append(gif, []byte("CANARY-GIF-GCE")...)
	gif = append(gif, 0x00, 0x2C, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 2, 0x44, 0x01, 0x00, 0x3B)
	res := mustCleanCore(t, gif)
	if bytes.Contains(res.Data, []byte("CANARY-GIF-GCE")) {
		t.Fatal("graphic control extra bytes kept")
	}
	if !bytes.Contains(res.Data, []byte{0x21, 0xF9, 0x04}) {
		t.Fatal("graphic control extension with its 4-byte body not kept")
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatal("extra bytes not listed under Removed")
	}
}

// An SEI NAL unit that mixes user data with a message the picture needs is left
// unchanged (its length cannot change), so the user data is in the output. It
// must be listed as kept, not removed. The fuzzer found the mismatch
// (FuzzMP4 seed 0b0fcf31ff0b0727): the second pass removed it again.
func TestSEIMixedNALReportedAsKept(t *testing.T) {
	userData := append(make([]byte, 16), []byte("CANARY-SEI-MIXED")...)
	nal := []byte{0x06, 0x05, byte(len(userData))}
	nal = append(nal, userData...)
	nal = append(nal, 0x01, 0x01, 0x00) // pic timing message, one byte
	nal = append(nal, 0x80)
	sample := append(binary.BigEndian.AppendUint32(nil, uint32(len(nal))), nal...)
	sample = append(sample, 0, 0, 0, 2, 0x65, 0x88)
	res := mustCleanCore(t, mfFile(sample, false))
	for _, f := range res.Report.Removed {
		if strings.Contains(f.Location, "H.264 SEI user data") {
			t.Fatalf("user data reported removed while it stays in the output: %q", f.Location)
		}
	}
	found := false
	for _, f := range res.Report.Kept {
		if strings.Contains(f.Location, "H.264 SEI user data") {
			found = true
		}
	}
	if !found {
		t.Fatal("user data in a mixed NAL unit not listed as kept")
	}
}
