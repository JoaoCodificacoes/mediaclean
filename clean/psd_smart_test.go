package clean

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
)

// psdItem is one descriptor item: a key and its encoded value (type code included).
type psdItem struct {
	key string
	val []byte
}

// psdKey encodes a descriptor key: a zero length for a four-byte key, else the length.
func psdKey(k string) []byte {
	if len(k) == 4 {
		return append([]byte{0, 0, 0, 0}, k...)
	}
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(k))), k...)
}

// psdBody encodes a descriptor body: empty name, null class, then the items.
func psdBody(items []psdItem) []byte {
	b := []byte{0, 0, 0, 0}
	b = append(b, psdKey("null")...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(items)))
	for _, it := range items {
		b = append(b, psdKey(it.key)...)
		b = append(b, it.val...)
	}
	return b
}

// psdDescriptor encodes a version-16 descriptor.
func psdDescriptor(items []psdItem) []byte {
	return append(binary.BigEndian.AppendUint32(nil, 16), psdBody(items)...)
}

// psdText encodes a TEXT value: a character count and UTF-16BE, with the NUL the
// corpus writes at the end.
func psdText(s string) []byte {
	b := append([]byte("TEXT"), 0, 0, 0, 0)
	units := []rune(s + "\x00")
	binary.BigEndian.PutUint32(b[4:], uint32(len(units)))
	for _, r := range units {
		b = binary.BigEndian.AppendUint16(b, uint16(r))
	}
	return b
}

// psdLong encodes a LONG value.
func psdLong(v uint32) []byte { return binary.BigEndian.AppendUint32([]byte("long"), v) }

// psdDouble encodes a DOUB value.
func psdDouble(v float64) []byte {
	return binary.BigEndian.AppendUint64([]byte("doub"), math.Float64bits(v))
}

// psdObjc encodes a nested descriptor value (no version prefix).
func psdObjc(items []psdItem) []byte { return append([]byte("Objc"), psdBody(items)...) }

const psdTestGUID = "fe5608a6-d2b4-3344-8959-a42156defed2"

// psdSmartBlock builds an soLD version 4 block whose descriptor has the items.
func psdSmartBlock(items []psdItem) []byte {
	return append(append([]byte("soLD"), 0, 0, 0, 4), psdDescriptor(items)...)
}

// psdPlacedBlock builds a plcL version 3 block: the Pascal ID, the header, and a
// warp descriptor with the items.
func psdPlacedBlock(id string, transform float64, items []psdItem) []byte {
	b := append([]byte("plcL"), 0, 0, 0, 3)
	b = append(b, byte(len(id)))
	b = append(b, id...)
	b = binary.BigEndian.AppendUint32(b, 1)  // page
	b = binary.BigEndian.AppendUint32(b, 1)  // total pages
	b = binary.BigEndian.AppendUint32(b, 16) // anti-alias
	b = binary.BigEndian.AppendUint32(b, 2)  // layer type
	for i := 0; i < 8; i++ {
		b = binary.BigEndian.AppendUint64(b, math.Float64bits(transform))
	}
	b = append(b, 0, 0, 0, 0) // warp version
	return append(b, psdDescriptor(items)...)
}

// psdCheckedFile is a PSD whose document level holds one tagged block.
func psdCheckedFile(key string, data []byte) []byte {
	return buildPSD(psdSpec{
		blocks: []psdBlock{{key: key, data: data}},
		merged: psdRawMerged(),
	})
}

// cleanSmart runs Clean on a file with one smart-object block.
func cleanSmart(t *testing.T, key string, blk []byte) (Result, error) {
	t.Helper()
	return Clean(context.Background(), psdCheckedFile(key, blk), Options{})
}

func TestPSDSmartObjectKeptWithIDsNamed(t *testing.T) {
	blk := psdSmartBlock([]psdItem{
		{"Idnt", psdText(psdTestGUID)},
		{"placed", psdText(psdTestGUID)},
		{"Trnf", psdLong(3)},
	})
	res, err := cleanSmart(t, "SoLd", blk)
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if !strings.Contains(string(res.Data), string(blk)) {
		t.Fatal("smart object block with a valid descriptor was not kept unchanged")
	}
	if txt := findingText(res); !strings.Contains(txt, "placed-object ID kept") || strings.Contains(txt, psdTestGUID) {
		t.Fatalf("want a finding for the kept ID without its value:\n%s", txt)
	}
	res, err = Clean(context.Background(), psdCheckedFile("SoLd", blk), Options{IncludeValues: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reportHasValue(res, psdTestGUID) {
		t.Fatalf("IncludeValues does not give the kept ID: %+v", res.Report.Kept)
	}
}

// reportHasValue reports whether a kept finding carries value.
func reportHasValue(res Result, value string) bool {
	for _, f := range res.Report.Kept {
		if f.Value == value {
			return true
		}
	}
	return false
}

func TestPSDSmartObjectUnknownKeyRefused(t *testing.T) {
	blk := psdSmartBlock([]psdItem{{"Idnt", psdText(psdTestGUID)}, {"Nm  ", psdLong(1)}})
	_, err := cleanSmart(t, "SoLd", blk)
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "Nm  ") {
		t.Fatalf("unknown key: want ErrUnsupported naming it, got %v", err)
	}
}

func TestPSDSmartObjectCanaryInTextRefused(t *testing.T) {
	blk := psdSmartBlock([]psdItem{{"Idnt", psdText(canary + ".psd")}})
	_, err := cleanSmart(t, "SoLd", blk)
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "not a GUID") {
		t.Fatalf("canary in top-level text: want ErrUnsupported (not a GUID), got %v", err)
	}
}

func TestPSDSmartObjectCanaryInNestedTextRefused(t *testing.T) {
	nested := psdObjc([]psdItem{{"placedLayerOCIOConversion", psdText(canary)}})
	blk := psdSmartBlock([]psdItem{{"Idnt", psdText(psdTestGUID)}, {"ClMg", nested}})
	_, err := cleanSmart(t, "SoLd", blk)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("canary in nested text: want ErrUnsupported, got %v", err)
	}
}

func TestPSDSmartObjectRawAndReferenceTypesRefused(t *testing.T) {
	for _, code := range []string{"alis", "tdta", "Pth ", "obj "} {
		val := append([]byte(code), 0, 0, 0, 0)
		blk := psdSmartBlock([]psdItem{{"Idnt", psdText(psdTestGUID)}, {"Trnf", val}})
		_, err := cleanSmart(t, "SoLd", blk)
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), code) {
			t.Fatalf("type %q: want ErrUnsupported naming it, got %v", code, err)
		}
	}
}

func TestPSDSmartObjectNonFiniteNumberRefused(t *testing.T) {
	blk := psdSmartBlock([]psdItem{{"Idnt", psdText(psdTestGUID)}, {"Rslt", psdDouble(math.NaN())}})
	if _, err := cleanSmart(t, "SoLd", blk); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("NaN: want ErrUnsupported, got %v", err)
	}
}

func TestPlacedLayerPascalIDCanaryRefused(t *testing.T) {
	blk := psdPlacedBlock(canary+strings.Repeat("y", 26), 0, []psdItem{{"warpStyle", []byte("enum")}})
	_, err := cleanSmart(t, "PlLd", blk)
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "not a GUID") {
		t.Fatalf("canary in Pascal ID: want ErrUnsupported (not a GUID), got %v", err)
	}
}

func TestPlacedLayerValidKeptAndWarpKeysChecked(t *testing.T) {
	ok := psdPlacedBlock(psdTestGUID, 0, []psdItem{{"warpStyle", []byte("enum\x00\x00\x00\x04none\x00\x00\x00\x04none")}})
	if _, err := cleanSmart(t, "PlLd", ok); err != nil {
		t.Fatalf("placed layer with a valid ID: %v", err)
	}
	bad := psdPlacedBlock(psdTestGUID, 0, []psdItem{{"fileName", psdLong(1)}})
	if _, err := cleanSmart(t, "PlLd", bad); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "fileName") {
		t.Fatalf("unknown warp key: want ErrUnsupported naming it, got %v", err)
	}
	inf := psdPlacedBlock(psdTestGUID, math.Inf(1), nil)
	if _, err := cleanSmart(t, "PlLd", inf); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("infinite transform: want ErrUnsupported, got %v", err)
	}
}

func TestPSDContentGeneratorKeys(t *testing.T) {
	ok := psdDescriptor([]psdItem{{"Brgh", psdLong(3)}, {"Cntr", psdLong(1)}, {"Vrsn", psdLong(1)}})
	if _, err := cleanSmart(t, "CgEd", ok); err != nil {
		t.Fatalf("content generator with allowed keys: %v", err)
	}
	bad := psdDescriptor([]psdItem{{"Brgh", psdLong(3)}, {"Path", psdLong(1)}})
	if _, err := cleanSmart(t, "CgEd", bad); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown content generator key: want ErrUnsupported, got %v", err)
	}
}

func TestPSDSmartObjectTrailingDataRefused(t *testing.T) {
	blk := append(psdSmartBlock([]psdItem{{"Idnt", psdText(psdTestGUID)}}), 'x', 'y')
	_, err := cleanSmart(t, "SoLd", blk)
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("data after descriptor: want ErrMalformed, got %v", err)
	}
}

// Smart objects normally sit in a layer, not at document level. The same checks
// apply there: a good block is accepted, one with an unknown key is refused.
func TestPSDLayerSmartObjectChecked(t *testing.T) {
	file := func(items []psdItem) []byte {
		blk := psdSmartBlock(items)
		extra := []byte{0, 0, 0, 0, 0, 0, 0, 0} // empty mask and blending data
		extra = append(extra, 1, 'a', 0, 0)     // name "a", padded to four bytes
		extra = append(extra, "8BIMSoLd"...)
		extra = binary.BigEndian.AppendUint32(extra, uint32(len(blk)))
		extra = append(extra, blk...)
		return buildPSD(psdSpec{layerInfo: psdLayerInfo(extra), merged: psdRawMerged()})
	}
	good := []psdItem{{"Idnt", psdText(psdTestGUID)}}
	if _, err := Clean(context.Background(), file(good), Options{}); err != nil {
		t.Fatalf("valid smart object in a layer: %v", err)
	}
	bad := append(good, psdItem{"Nm  ", psdLong(1)})
	_, err := Clean(context.Background(), file(bad), Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "Nm  ") {
		t.Fatalf("unknown key in a layer: want ErrUnsupported naming it, got %v", err)
	}
}
