package clean

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

// arwSR2Tags decrypts the SR2 window at off with length n and returns its tags.
func arwSR2Tags(t *testing.T, data []byte, off, n int) []uint16 {
	t.Helper()
	win := append([]byte(nil), data[off:off+n]...)
	arwKeystream(win, arwKey)
	cnt := int(binary.LittleEndian.Uint16(win))
	var tags []uint16
	for i := 0; i < cnt; i++ {
		tags = append(tags, binary.LittleEndian.Uint16(win[2+12*i:]))
	}
	return tags
}

// arwSR2Window reads the SR2 sub-IFD window offset and length from the cleaned file.
func arwSR2Window(t *testing.T, data []byte, lay arwLayout) (int, int) {
	t.Helper()
	off := cr2Find(data, lay.sr2Table, 0x7200)
	n := cr2Find(data, lay.sr2Table, 0x7201)
	if off < 0 || n < 0 {
		t.Fatal("SR2 table lost its offset or length")
	}
	return off, n
}

func TestARWGeneratedFileHasCanaries(t *testing.T) {
	data, _ := arwGenerate("DSC-HX95")
	if !bytes.Contains(data, []byte(canary+"-software")) {
		t.Fatal("generated file has no plain canary; the test would prove nothing")
	}
}

func TestARWCanariesRemoved(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	res := cr2Clean(t, data)
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatalf("a plain canary survived cleaning")
	}
	off, n := arwSR2Window(t, res.Data, lay)
	win := append([]byte(nil), res.Data[off:off+n]...)
	arwKeystream(win, arwKey)
	if bytes.Contains(win, []byte(canary)) {
		t.Fatal("the SR2 string canary survived cleaning")
	}
}

func TestARWKeepsDecodingEntries(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	res := cr2Clean(t, data)
	ifd0 := lay.ifd0
	for _, tag := range []uint16{0x010f, 0x0110, 0x0112, 0x014a, 0x8769, 0xc634} {
		if cr2Find(res.Data, ifd0, tag) < 0 {
			t.Errorf("IFD0 lost tag %#x", tag)
		}
	}
	for _, tag := range []uint16{0x0131, 0x8825} {
		if arwEntry(res.Data, ifd0, tag) >= 0 {
			t.Errorf("IFD0 kept private tag %#x", tag)
		}
	}
	raw := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, ifd0, 0x014a)+8:]))
	for _, tag := range []uint16{0x0100, 0x0111, 0x0117, 0x7010, 0x7310, 0x7313, 0xc61d} {
		if arwEntry(res.Data, raw, tag) < 0 {
			t.Errorf("raw IFD lost tag %#x", tag)
		}
	}
	exif := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, ifd0, 0x8769)+8:]))
	mk := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, exif, 0x927c)+8:]))
	if arwEntry(res.Data, mk, 0xb001) < 0 {
		t.Error("maker note lost the model ID 0xb001")
	}
	if arwEntry(res.Data, mk, 0x0010) >= 0 {
		t.Error("maker note kept the private text tag 0x0010")
	}
	if arwEntry(res.Data, raw, 0x7f00) >= 0 {
		t.Error("raw IFD kept the private string tag 0x7f00")
	}
	p := arwEntry(res.Data, raw, 0x7313)
	vo := int(binary.LittleEndian.Uint32(res.Data[p+8:]))
	if got := binary.LittleEndian.Uint16(res.Data[vo:]); got != 1024 {
		t.Errorf("white balance value = %d, want 1024", got)
	}
}

func TestARWSR2KeepsKnownOnly(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	res := cr2Clean(t, data)
	off, n := arwSR2Window(t, res.Data, lay)
	tags := arwSR2Tags(t, res.Data, off, n)
	if len(tags) != 2 || tags[0] != 0x7310 || tags[1] != 0x7313 {
		t.Fatalf("SR2 tags after cleaning = %#v, want 0x7310 and 0x7313 only", tags)
	}
}

func TestARWRefusesUnlistedBody(t *testing.T) {
	data, _ := arwGenerate("DSLR-A100")
	_, err := Clean(t.Context(), data, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestARWIdempotent(t *testing.T) {
	data, _ := arwGenerate("DSC-HX95")
	first := cr2Clean(t, data).Data
	second := cr2Clean(t, first).Data
	if !bytes.Equal(first, second) {
		t.Fatal("a second pass changed the cleaned file")
	}
}

func TestARWHostileOffsetsAreRefused(t *testing.T) {
	cases := []struct {
		name  string
		patch func(data []byte, lay arwLayout)
	}{
		{"sr2 window past the file", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint32(d[arwEntry(d, l.sr2Table, 0x7201)+8:], 0x7fffffff)
		}},
		{"sr2 key missing", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint16(d[arwEntry(d, l.sr2Table, 0x7221):], 0xfffe)
		}},
		{"raw pointer missing", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint16(d[arwEntry(d, l.ifd0, 0x014a):], 0xfffe)
		}},
		{"raw IFD count huge", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint16(d[l.raw:], 0xffff)
		}},
		{"ifd0 offset past the file", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint32(d[4:], 0x7ffffff0)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, lay := arwGenerate("DSC-HX95")
			c.patch(data, lay)
			if _, err := Clean(t.Context(), data, Options{}); err == nil {
				t.Fatal("hostile file was accepted")
			}
		})
	}
}

// TestARWMutationsDoNotPanic flips bytes in the generated file, one at a time
// across the whole file, and checks the cleaner returns instead of panicking.
func TestARWMutationsDoNotPanic(t *testing.T) {
	data, _ := arwGenerate("DSC-HX95")
	for i := 0; i < len(data); i += 7 {
		m := append([]byte(nil), data...)
		m[i] ^= 0xff
		_, _ = Clean(t.Context(), m, Options{})
	}
}

// TestARWTiledRawIsKeptByteExact checks that a tiled, compression 7 raw IFD keeps
// its tile bytes unchanged, keeps compression 7 and the tile arrays, and zeroes
// the canary in the gap.
func TestARWTiledRawIsKeptByteExact(t *testing.T) {
	data, lay := arwGenerateTiled("ILCE-7M4")
	if !bytes.Contains(data, []byte(canary+"-gap")) {
		t.Fatal("tiled file has no gap canary; the test would prove nothing")
	}
	res := cr2Clean(t, data)
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("gap canary survived cleaning")
	}
	if !bytes.Contains(res.Data, bytes.Repeat([]byte{0xa7}, 96)) || !bytes.Contains(res.Data, bytes.Repeat([]byte{0x3c}, 96)) {
		t.Fatal("tile bytes were changed or removed")
	}
	raw := lay.raw
	if got := cr2Find(res.Data, raw, 0x0103); got != 7 {
		t.Fatalf("compression after cleaning = %d, want 7", got)
	}
	if arwEntry(res.Data, raw, 0x0144) < 0 || arwEntry(res.Data, raw, 0x0145) < 0 {
		t.Fatal("tile arrays were dropped")
	}
}

// TestARWTileWithoutArrayIsRefused checks that a tile tag whose array has the
// wrong type is refused rather than cleaned.
func TestARWTileWithoutArrayIsRefused(t *testing.T) {
	data, lay := arwGenerateTiled("ILCE-7M4")
	binary.LittleEndian.PutUint16(data[arwEntry(data, lay.raw, 0x0144)+2:], 2) // ASCII
	if _, err := Clean(t.Context(), data, Options{}); err == nil {
		t.Fatal("tile array of the wrong type was accepted")
	}
}

// TestARWReportMatchesOutput checks that the kept findings state the entries that
// are really in the output, and that the unknown canary (tag 0x7731 with the value
// 0x77317731) is gone from both the raw IFD and the SR2 sub-IFD.
func TestARWReportMatchesOutput(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	res := cr2Clean(t, data)
	raw := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, lay.ifd0, 0x014a)+8:]))
	if arwEntry(res.Data, raw, 0x7731) >= 0 {
		t.Error("raw IFD kept the unknown canary tag 0x7731")
	}
	off, n := arwSR2Window(t, res.Data, lay)
	win := append([]byte(nil), res.Data[off:off+n]...)
	arwKeystream(win, arwKey)
	present := int(binary.LittleEndian.Uint16(win))
	for i := 0; i < present; i++ {
		if binary.LittleEndian.Uint16(win[2+12*i:]) == 0x7731 {
			t.Error("SR2 sub-IFD kept the unknown canary tag 0x7731")
		}
	}
	var keptSR2 = -1
	for _, f := range res.Report.Kept {
		if strings.Contains(f.Location, "Sony SR2 picture entries kept") {
			keptSR2 = f.Count
		}
	}
	if keptSR2 < 0 {
		t.Fatal("no kept finding for the SR2 picture entries")
	}
	if keptSR2 != present {
		t.Errorf("kept finding says %d SR2 entries, output has %d", keptSR2, present)
	}
}

// TestARWRawIFDTypeChecked checks that a numeric raw-IFD tag with a text type is
// dropped: the type check, not only the tag name, decides what is kept.
func TestARWRawIFDTypeChecked(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	p := arwEntry(data, lay.raw, 0x7011)
	if p < 0 {
		t.Fatal("fixture has no 0x7011 entry to patch")
	}
	binary.LittleEndian.PutUint16(data[p+2:], 2) // ASCII: text, not a number
	res := cr2Clean(t, data)
	raw := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, lay.ifd0, 0x014a)+8:]))
	if arwEntry(res.Data, raw, 0x7011) >= 0 {
		t.Fatal("raw IFD kept numeric tag 0x7011 with a text type")
	}
}

// TestARWMakerModelIDTypeChecked checks that the model ID is kept only with its
// numeric type.
func TestARWMakerModelIDTypeChecked(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	exif := int(binary.LittleEndian.Uint32(data[arwEntry(data, lay.ifd0, 0x8769)+8:]))
	mk := int(binary.LittleEndian.Uint32(data[arwEntry(data, exif, 0x927c)+8:]))
	p := arwEntry(data, mk, 0xb001)
	if p < 0 {
		t.Fatal("fixture has no model ID to patch")
	}
	binary.LittleEndian.PutUint16(data[p+2:], 2)
	res := cr2Clean(t, data)
	exif2 := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, lay.ifd0, 0x8769)+8:]))
	mk2 := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, exif2, 0x927c)+8:]))
	if arwEntry(res.Data, mk2, 0xb001) >= 0 {
		t.Fatal("maker note kept the model ID with a text type")
	}
}
