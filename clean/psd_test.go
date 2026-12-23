package clean

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"strings"
	"testing"
)

// psdRes is one image resource to write.
type psdRes struct {
	id   uint16
	data []byte
}

// psdBlock is one document-level or layer-level tagged block to write.
type psdBlock struct {
	key  string
	data []byte
}

// psdSpec describes a small PSD (version 1) or PSB (version 2) file.
type psdSpec struct {
	big       bool
	res       []psdRes
	blocks    []psdBlock
	layerInfo []byte // raw layer info body (count, records, channels), may be empty
	merged    []byte // raw merged image: 2-byte compression then data
}

// buildPSD writes a PSD or PSB file from spec.
func buildPSD(s psdSpec) []byte {
	var b []byte
	ver := uint16(1)
	if s.big {
		ver = 2
	}
	b = append(b, "8BPS"...)
	b = binary.BigEndian.AppendUint16(b, ver)
	b = append(b, make([]byte, 6)...)
	b = binary.BigEndian.AppendUint16(b, 3) // channels
	b = binary.BigEndian.AppendUint32(b, 2) // height
	b = binary.BigEndian.AppendUint32(b, 2) // width
	b = binary.BigEndian.AppendUint16(b, 8) // depth
	b = binary.BigEndian.AppendUint16(b, 3) // RGB
	b = binary.BigEndian.AppendUint32(b, 0) // colour mode data

	var res []byte
	for _, r := range s.res {
		res = append(res, "8BIM"...)
		res = binary.BigEndian.AppendUint16(res, r.id)
		res = append(res, 0, 0) // empty name, padded to even length
		res = binary.BigEndian.AppendUint32(res, uint32(len(r.data)))
		res = append(res, r.data...)
		if len(r.data)%2 == 1 {
			res = append(res, 0)
		}
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(res)))
	b = append(b, res...)

	var lm []byte
	if len(s.layerInfo) > 0 {
		li := s.layerInfo
		if s.big {
			lm = binary.BigEndian.AppendUint64(lm, uint64(len(li)))
		} else {
			lm = binary.BigEndian.AppendUint32(lm, uint32(len(li)))
		}
		lm = append(lm, li...)
	} else if s.big {
		lm = binary.BigEndian.AppendUint64(lm, 0)
	} else {
		lm = binary.BigEndian.AppendUint32(lm, 0)
	}
	for _, k := range s.blocks {
		lm = append(lm, "8BIM"...)
		lm = append(lm, k.key...)
		if s.big && psdBigKeys[k.key] {
			lm = binary.BigEndian.AppendUint64(lm, uint64(len(k.data)))
		} else {
			lm = binary.BigEndian.AppendUint32(lm, uint32(len(k.data)))
		}
		lm = append(lm, k.data...)
		for len(lm)%4 != 0 {
			lm = append(lm, 0)
		}
	}
	if s.big {
		b = binary.BigEndian.AppendUint64(b, uint64(len(lm)))
	} else {
		b = binary.BigEndian.AppendUint32(b, uint32(len(lm)))
	}
	b = append(b, lm...)
	b = append(b, s.merged...)
	return b
}

// psdRawMerged is a 2x2, 8-bit, 3-channel raw merged image with known pixels.
func psdRawMerged() []byte {
	px := make([]byte, 0, 2+12)
	px = append(px, 0, 0) // raw
	for c := 0; c < 3; c++ {
		px = append(px, byte(10+c), byte(20+c), byte(30+c), byte(40+c))
	}
	return px
}

// psdCanaryFile carries the canary in resources, blocks and a layer name.
func psdCanaryFile(big bool) []byte {
	c := []byte(canary)
	return buildPSD(psdSpec{
		big: big,
		res: []psdRes{
			{id: 1034, data: append([]byte("copyright "), c...)},
			{id: 1058, data: append([]byte("exif "), c...)},
			{id: 1060, data: append([]byte("<x:xmpmeta>"), c...)},
			{id: 1057, data: append([]byte("Adobe Photoshop "), c...)},
			{id: 2000, data: []byte("layer comp ")},
		},
		blocks: []psdBlock{
			{key: "shmd", data: append([]byte("timeline "), c...)},
			{key: "lnk2", data: append([]byte("/Users/"), c...)},
		},
		merged: psdRawMerged(),
	})
}

func TestPSDCanaryRemoved(t *testing.T) {
	for _, big := range []bool{false, true} {
		data := psdCanaryFile(big)
		if !bytes.Contains(data, []byte(canary)) {
			t.Fatal("test file lacks the canary")
		}
		res := mustClean(t, data, Options{})
		if bytes.Contains(res.Data, []byte(canary)) {
			t.Fatalf("big=%v: canary survives cleaning", big)
		}
	}
}

func TestPSDMergedImageUnchanged(t *testing.T) {
	data := buildPSD(psdSpec{merged: psdRawMerged()})
	res := mustClean(t, data, Options{})
	if !bytes.HasSuffix(res.Data, psdRawMerged()) {
		t.Fatalf("merged image changed: got tail %x", res.Data[len(res.Data)-14:])
	}
}

func TestPSDUnknownResourceAndBlockRemoved(t *testing.T) {
	data := buildPSD(psdSpec{
		res:    []psdRes{{id: 9999, data: []byte("secret " + canary)}},
		blocks: []psdBlock{{key: "zzzz", data: []byte("secret " + canary)}},
		merged: psdRawMerged(),
	})
	res := mustClean(t, data, Options{})
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("unknown resource or block survives cleaning")
	}
	if countKind(res.Report.Removed, KindUnknownBlock) < 2 {
		t.Fatalf("unknown blocks not reported: %+v", res.Report.Removed)
	}
}

func TestPSDSmartObjectRefused(t *testing.T) {
	data := buildPSD(psdSpec{
		blocks: []psdBlock{{key: "SoLd", data: []byte("embedded")}},
		merged: psdRawMerged(),
	})
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("smart object: want ErrUnsupported, got %v", err)
	}
}

func TestPSDIdempotent(t *testing.T) {
	data := psdCanaryFile(false)
	first := mustClean(t, data, Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("second clean changed the bytes")
	}
	if n := len(second.Report.Removed); n != 0 {
		t.Fatalf("second clean removed %d items: %+v", n, second.Report.Removed)
	}
}

func TestPSDTruncationNoPanic(t *testing.T) {
	data := psdCanaryFile(false)
	for n := 0; n < len(data); n++ {
		_, _ = Clean(context.Background(), data[:n], Options{})
	}
}

func TestPSDBadLengthsRefused(t *testing.T) {
	data := psdCanaryFile(false)
	// Lie about the image resource section length: it must not read past the file.
	bad := append([]byte(nil), data...)
	binary.BigEndian.PutUint32(bad[26+4:26+8], 0xFFFFFFF0)
	if _, err := Clean(context.Background(), bad, Options{}); err == nil {
		t.Fatal("oversized resource section accepted")
	}
}

// TestPSDVersionFlagKept checks that the merged-data flag of image resource 1057
// survives, while the writer and reader names are emptied.
func TestPSDVersionFlagKept(t *testing.T) {
	var v []byte
	v = binary.BigEndian.AppendUint32(v, 1) // version
	v = append(v, 1)                        // hasRealMergedData
	v = binary.BigEndian.AppendUint32(v, uint32(len("Photoshop")))
	for _, r := range "Photoshop" {
		v = binary.BigEndian.AppendUint16(v, uint16(r))
	}
	v = binary.BigEndian.AppendUint32(v, 0) // reader name: empty
	v = binary.BigEndian.AppendUint32(v, 1) // file version
	data := buildPSD(psdSpec{res: []psdRes{{id: 1057, data: v}}, merged: psdRawMerged()})
	res := mustClean(t, data, Options{})
	if bytes.Contains(res.Data, []byte("Photoshop")) {
		t.Fatal("writer name survives")
	}
	kept, ok := psdVersionInfo(v)
	if !ok || len(kept) != 17 || kept[4] != 1 {
		t.Fatalf("version info rebuilt as %x (ok=%v)", kept, ok)
	}
	// A second clean finds the names already empty and removes nothing.
	again := mustClean(t, res.Data, Options{})
	if n := len(again.Report.Removed); n != 0 {
		t.Fatalf("second clean removes %d items: %+v", n, again.Report.Removed)
	}
}

// TestPSDTrailingAfterMergedReported appends bytes after the merged image. They
// are not part of the file and must be removed and reported.
func TestPSDTrailingAfterMergedReported(t *testing.T) {
	junk := []byte(strings.Repeat("J", 20))
	data := buildPSD(psdSpec{merged: append(psdRawMerged(), junk...)})
	res := mustClean(t, data, Options{})
	if bytes.Contains(res.Data, junk) {
		t.Fatal("trailing bytes survive cleaning")
	}
	if n := countKind(res.Report.Removed, KindTrailing); n < 1 {
		t.Fatalf("trailing bytes not reported: %+v", res.Report.Removed)
	}
}

// TestPSDZeroPaddingReported checks that zero bytes after the layer and mask
// section are removed and reported, not parsed as a block.
func TestPSDZeroPaddingReported(t *testing.T) {
	// The layer and mask section holds a zero layer-info length (4 bytes) and two
	// zero padding bytes after it.
	base := buildPSD(psdSpec{merged: psdRawMerged()})
	lmAt := 26 + 4 + 4 // header, colour mode data, empty resources
	patched := append([]byte(nil), base[:lmAt]...)
	patched = binary.BigEndian.AppendUint32(patched, 6)
	patched = append(patched, make([]byte, 6)...)
	// Skip the old section length and its 4-byte body, which is the zero layer-info length.
	patched = append(patched, base[lmAt+8:]...)
	res := mustClean(t, patched, Options{})
	if n := countKind(res.Report.Removed, KindTrailing); n != 2 {
		t.Fatalf("zero padding reported as %d, want exactly 2: %+v", n, res.Report.Removed)
	}
}

// psdLayerInfo builds a layer info body with one layer whose extra data is extra.
// The layer has one channel of one byte.
func psdLayerInfo(extra []byte) []byte {
	var b []byte
	b = binary.BigEndian.AppendUint16(b, 1) // layer count
	b = binary.BigEndian.AppendUint32(b, 0) // top
	b = binary.BigEndian.AppendUint32(b, 0) // left
	b = binary.BigEndian.AppendUint32(b, 1) // bottom
	b = binary.BigEndian.AppendUint32(b, 1) // right
	b = binary.BigEndian.AppendUint16(b, 1) // channel count
	b = binary.BigEndian.AppendUint16(b, 0) // channel id
	b = binary.BigEndian.AppendUint32(b, 3) // channel length: compression and one byte
	b = append(b, "8BIM"...)
	b = append(b, "norm"...)
	b = append(b, 255, 0, 0, 0) // opacity, clipping, flags, filler
	b = binary.BigEndian.AppendUint32(b, uint32(len(extra)))
	b = append(b, extra...)
	b = append(b, 0, 0, 0x7f) // channel data: compression 0 and one pixel byte
	return b
}

// TestPSDAdjustmentParametersKept checks that the colour lookup block, which
// holds the parameters of an adjustment layer, is kept with its data.
func TestPSDAdjustmentParametersKept(t *testing.T) {
	extra := []byte{0, 0, 0, 0, 0, 0, 0, 0} // empty mask and blending data
	extra = append(extra, 1, 'a', 0, 0)     // name "a", padded to four bytes
	extra = append(extra, "8BIM"...)
	extra = append(extra, "clrL"...)
	extra = binary.BigEndian.AppendUint32(extra, 4)
	extra = append(extra, "LUT!"...)
	data := buildPSD(psdSpec{layerInfo: psdLayerInfo(extra), merged: psdRawMerged()})
	res := mustClean(t, data, Options{})
	if !bytes.Contains(res.Data, []byte("clrL\x00\x00\x00\x04LUT!")) {
		t.Fatal("colour lookup block is not kept with its data")
	}
	if countKind(res.Report.Removed, KindUnknownBlock) != 0 {
		t.Fatalf("adjustment block reported as unknown: %+v", res.Report.Removed)
	}
}

// TestPSDBitFlipsNoPanic flips single bits at seeded positions. Every call must
// return a result or a typed error, and a result must clean again to itself.
func TestPSDBitFlipsNoPanic(t *testing.T) {
	rng := rand.New(rand.NewSource(7731))
	for _, big := range []bool{false, true} {
		base := psdCanaryFile(big)
		for i := 0; i < 1500; i++ {
			data := append([]byte(nil), base...)
			pos := rng.Intn(len(data))
			data[pos] ^= 1 << uint(rng.Intn(8))
			res, err := Clean(context.Background(), data, Options{})
			if err != nil {
				if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrLimit) {
					t.Fatalf("flip at %d: untyped error %v", pos, err)
				}
				continue
			}
			again, err := Clean(context.Background(), res.Data, Options{})
			if err != nil || !bytes.Equal(again.Data, res.Data) {
				t.Fatalf("flip at %d: result does not clean to itself (%v)", pos, err)
			}
		}
	}
}

// TestPSDFixedResourceLengthChecked checks that a fixed-size resource with extra
// bytes does not carry them through: resolution info is 16 bytes.
func TestPSDFixedResourceLengthChecked(t *testing.T) {
	resInfo := make([]byte, 16)
	binary.BigEndian.PutUint32(resInfo[0:4], 72<<16) // horizontal resolution
	data := buildPSD(psdSpec{
		res:    []psdRes{{id: 1005, data: append(resInfo, []byte(canary)...)}},
		merged: psdRawMerged(),
	})
	res := mustClean(t, data, Options{})
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("extra bytes of a fixed-size resource survive")
	}
	if countKind(res.Report.Removed, KindTrailing) < 1 {
		t.Fatalf("extra bytes not reported: %+v", res.Report.Removed)
	}
}

// TestPSDResourceNamesEmptied checks that the Pascal name in a resource header is
// removed, and that clipping path text is kept and listed as user text.
func TestPSDResourceNamesEmptied(t *testing.T) {
	// Build the image resource section by hand: a header name with the canary.
	var res []byte
	name := append([]byte{byte(len(canary))}, canary...)
	if len(name)%2 == 1 {
		name = append(name, 0) // Pascal string padded to an even length
	}
	res = append(res, "8BIM"...)
	res = binary.BigEndian.AppendUint16(res, 1028)
	res = append(res, name...)
	res = binary.BigEndian.AppendUint32(res, 0)
	clip := append([]byte{5}, []byte("clip1")...) // Pascal name, length 6 (even)
	res = append(res, "8BIM"...)
	res = binary.BigEndian.AppendUint16(res, 2999)
	res = append(res, 0, 0)
	res = binary.BigEndian.AppendUint32(res, uint32(len(clip)))
	res = append(res, clip...)
	data := buildPSD(psdSpec{merged: psdRawMerged()})
	// Splice the section in place of the empty one: the resource length is at offset 30.
	out := append([]byte(nil), data[:30]...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(res)))
	out = append(out, res...)
	out = append(out, data[34:]...)
	cleaned := mustClean(t, out, Options{IncludeValues: true})
	if bytes.Contains(cleaned.Data, []byte(canary)) {
		t.Fatal("resource header name survives")
	}
	found := false
	for _, f := range cleaned.Report.Kept {
		if f.Kind == KindUserData && f.Value == "clip1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("clipping path text not listed as kept: %+v", cleaned.Report.Kept)
	}
}

// psdZipMerged returns a ZIP-compressed merged image (compression 2) of the
// 2x2 RGB test picture, followed by junk bytes.
func psdZipMerged(junk []byte) []byte {
	var raw bytes.Buffer
	for c := 0; c < 3; c++ {
		raw.Write([]byte{byte(10 + c), byte(20 + c), byte(30 + c), byte(40 + c)})
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(raw.Bytes())
	w.Close()
	out := append([]byte{0, 2}, z.Bytes()...)
	return append(out, junk...)
}

// TestPSDZipMergedImageEndFound checks that the end of a ZIP-compressed merged
// image is found by inflating it, and bytes after the stream are removed and
// reported.
func TestPSDZipMergedImageEndFound(t *testing.T) {
	junk := []byte(strings.Repeat("J", 20))
	data := buildPSD(psdSpec{merged: psdZipMerged(junk)})
	res := mustClean(t, data, Options{})
	if bytes.Contains(res.Data, junk) {
		t.Fatal("bytes after the ZIP stream survive")
	}
	if countKind(res.Report.Removed, KindTrailing) < len(junk) {
		t.Fatalf("bytes after the ZIP stream not reported: %+v", res.Report.Removed)
	}
	again := mustClean(t, res.Data, Options{})
	if !bytes.Equal(again.Data, res.Data) || len(again.Report.Removed) != 0 {
		t.Fatal("cleaned ZIP image is not stable on a second clean")
	}
}
