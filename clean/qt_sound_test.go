package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// qtSoundV1Payload is the sound description payload (the bytes after the sample
// entry's reserved and data reference fields) of a QuickTime version 1 entry:
// the 20-byte base fields with version 1, then the four version 1 fields, then
// the child boxes.
func qtSoundV1Payload(children ...[]byte) []byte {
	p := make([]byte, 20)
	binary.BigEndian.PutUint16(p[0:2], 1) // version 1
	p = append(p, beU32(1024, 2048, 4096, 2)...)
	for _, c := range children {
		p = append(p, c...)
	}
	return p
}

// qtSoundV2Payload is a version 2 entry: the base fields with version 2, then
// sizeOfStructOnly (72, which counts itself and the fixed fields), then the
// fixed fields, then the children.
func qtSoundV2Payload(children ...[]byte) []byte {
	p := make([]byte, 20)
	binary.BigEndian.PutUint16(p[0:2], 2)
	p = append(p, beU32(72)...)
	p = append(p, make([]byte, 68)...)
	for _, c := range children {
		p = append(p, c...)
	}
	return p
}

// TestMP4QuickTimeVersionOneAACIsCleaned: an AAC track written with a QuickTime
// version 1 sound description is common for phone video. Its stsz sizes are the
// real packet sizes, so the track is kept. The wave box is parsed by allow-list:
// the format and esds boxes stay, and an unknown child with a canary is removed.
func TestMP4QuickTimeVersionOneAACIsCleaned(t *testing.T) {
	esds := testBox("esds", beU32(0), []byte{0x03, 0x19})
	wave := testBox("wave",
		testBox("frma", []byte("mp4a")),
		esds,
		testBox("name", []byte("CANARY7731 wave name")),
		testBox("enda", beU32(0)[:2]),
		beU32(8, 0), // QuickTime's wave terminator: size 8, no type
	)
	payload := qtSoundV1Payload(wave)
	fx := buildMP4("soun", "mp4a", payload, nil, nil)
	res := mustClean(t, fx.file, Options{})
	if !bytes.Contains(res.Data, bytes.Join(fx.samples, nil)) {
		t.Fatal("audio packets changed or lost")
	}
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("unknown child of wave survived")
	}
	if !bytes.Contains(res.Data, esds) {
		t.Fatal("esds inside wave was not kept")
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatal("removed wave child not reported")
	}
	if !bytes.Contains(res.Data, beU32(8, 0)) {
		t.Fatal("wave terminator was removed")
	}
}

// TestMP4QuickTimeVersionTwoAACIsCleaned: the same for a version 2 description.
func TestMP4QuickTimeVersionTwoAACIsCleaned(t *testing.T) {
	esds := testBox("esds", beU32(0), []byte{0x03, 0x19})
	fx := buildMP4("soun", "mp4a", qtSoundV2Payload(testBox("wave", esds)), nil, nil)
	res := mustClean(t, fx.file, Options{})
	if !bytes.Contains(res.Data, bytes.Join(fx.samples, nil)) {
		t.Fatal("audio packets changed or lost")
	}
	if !bytes.Contains(res.Data, esds) {
		t.Fatal("esds inside wave was not kept")
	}
}

// TestMP4QuickTimeVersionOnePCMIsRefused: PCM sample sizes depend on the version
// 1 fields (samples per packet, bytes per frame) and cannot be read from stsz
// alone, so a PCM track with a version 1 description is refused.
func TestMP4QuickTimeVersionOnePCMIsRefused(t *testing.T) {
	fx := buildMP4("soun", "twos", qtSoundV1Payload(), nil, nil)
	_, err := Clean(context.Background(), fx.file, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestMP4QuickTimeVersionZeroWaveIsFiltered: a version 0 sound description can
// carry a wave box too; its unknown children are removed the same way.
func TestMP4QuickTimeVersionZeroWaveIsFiltered(t *testing.T) {
	esds := testBox("esds", beU32(0), []byte{0x03, 0x19})
	wave := testBox("wave", testBox("name", []byte("CANARY7731 v0")), esds)
	payload := append(make([]byte, 20), wave...)
	fx := buildMP4("soun", "mp4a", payload, nil, nil)
	res := mustClean(t, fx.file, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("unknown child of a version 0 wave survived")
	}
	if !bytes.Contains(res.Data, esds) {
		t.Fatal("esds inside wave was not kept")
	}
}
