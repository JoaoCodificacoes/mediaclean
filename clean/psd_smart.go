package clean

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Smart objects and placed layers. Four tagged blocks refer to a file or carry a
// placed transform: PlLd and SoLE (placed-layer data: kind "plcL", version 3, a
// Pascal unique ID, the page numbers, a transform, then a warp descriptor), SoLd
// (smart object data: kind "soLD", version 4 or 5, then a descriptor with the
// unique IDs and the transform) and CgEd (a content generator descriptor, used by
// adjustment and fill layers).
//
// The file a smart object shows is a linked-file block of the same layer, which
// psdCleanLinked cleans. The block is kept only when the whole structure is
// checked, nested values included:
//   - every descriptor key, at every depth, is on the allow-list of its parent;
//   - every value has a type on the allow-list. Reference, alias, path and raw
//     data types are refused, because they can carry a path or a file;
//   - every text value is a GUID (ignoring one trailing NUL) and not empty;
//   - every floating-point value is finite;
//   - the placed-layer ID is a GUID and the 16 + 64 header bytes are validated.
//
// Anything else refuses the file with the key or type named. The IDs kept are
// listed in the report, because they match the embedded file.

// psdSmartKeys are the tagged blocks checked by psdCheckSmart.
var psdSmartKeys = keySet([]string{"PlLd", "SoLE", "SoLd", "CgEd"})

// psdWarpKeys are the top-level keys of a placed-layer warp descriptor.
var psdWarpKeys = keySet([]string{
	"warpStyle", "warpValue", "warpPerspective", "warpPerspectiveOther",
	"warpRotate", "bounds", "uOrder", "vOrder", "customEnvelopeWarp",
})

// psdSoLdKeys are the top-level keys of a smart object descriptor. Idnt and
// placed are the IDs that match the embedded file.
var psdSoLdKeys = keySet([]string{
	"Idnt", "placed", "PgNm", "totalPages", "Crop", "frameStep", "duration",
	"frameCount", "Annt", "Type", "Trnf", "nonAffineTransform", "warp", "Sz  ",
	"Rslt", "comp", "compInfo", "ClMg",
})

// psdCgEdKeys are the top-level keys of a content generator descriptor (the
// brightness and contrast, and the fill settings seen in the corpus).
var psdCgEdKeys = keySet([]string{
	"Vrsn", "Brgh", "Cntr", "means", "Lab ", "useLegacy", "Auto",
})

// psdSmartChildKeys lists the keys allowed inside each nested descriptor, by the
// key of the value that holds it. A key with no entry has no allowed children.
var psdSmartChildKeys = map[string]map[string]bool{
	"warp":               psdWarpKeys,
	"bounds":             keySet([]string{"Btom", "Left", "Rght", "Top "}),
	"customEnvelopeWarp": keySet([]string{"meshPoints"}),
	"meshPoints":         keySet([]string{"Hrzn", "Vrtc"}),
	"Sz  ":               keySet([]string{"Hght", "Wdth"}),
	"compInfo":           keySet([]string{"compID", "originalCompID"}),
	"duration":           keySet([]string{"numerator", "denominator"}),
	"frameStep":          keySet([]string{"numerator", "denominator"}),
	"ClMg":               keySet([]string{"placedLayerOCIOConversion"}),
}

// psdSmartValueTypes are the value types a smart-object block may use. Reference
// ("obj "), alias ("alis"), path ("Pth "), raw data ("tdta") and the class and
// global types are not on the list.
var psdSmartValueTypes = keySet([]string{"Objc", "VlLs", "ObAr", "doub", "UntF", "UnFl", "long", "bool", "enum", "TEXT"})

// psdIsGUID is the shape of an ID: 8-4-4-4-12 hexadecimal digits.
func psdIsGUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

// psdSmartState collects the IDs kept by one block's check.
type psdSmartState struct {
	ids []string
}

// psdCheckSmart checks a smart-object block and everything it holds. It returns
// an error when the block cannot be checked, has a key or type that is not on
// its allow-list, or has data after the descriptor. Otherwise it records the
// kept IDs and returns nil; the caller keeps the block unchanged.
func psdCheckSmart(j *job, key string, blk []byte, where string) error {
	st := &psdSmartState{}
	if err := psdCheckBlock(key, blk, st); err != nil {
		switch {
		case isSmartRefusal(err):
			return fmt.Errorf("%w: %s %s %v", ErrUnsupported, where, key, err)
		case errors.Is(err, ErrMalformed):
			return fmt.Errorf("%s %s: %w", where, key, err)
		}
		return fmt.Errorf("%w: %s %s block cannot be checked: %v", ErrUnsupported, where, key, err)
	}
	for _, id := range st.ids {
		j.keepText(KindStructure, fmt.Sprintf("%s %s placed-object ID kept, matches the embedded file", where, key), id)
	}
	j.keep(KindStructure, fmt.Sprintf("%s %s smart object descriptor (every key and value checked)", where, key), 1)
	return nil
}

// smartRefusal marks an error that names a key or type the cleaner refuses.
type smartRefusal struct{ msg string }

func (e smartRefusal) Error() string { return e.msg }

func isSmartRefusal(err error) bool {
	_, ok := err.(smartRefusal)
	return ok
}

// psdCheckBlock finds the descriptor of a block and checks it.
func psdCheckBlock(key string, blk []byte, st *psdSmartState) error {
	if key == "CgEd" {
		return psdCheckDescriptor(blk, 0, psdCgEdKeys, st)
	}
	if len(blk) < 8 {
		return fmt.Errorf("block is shorter than its header")
	}
	kind, version := string(blk[0:4]), binary.BigEndian.Uint32(blk[4:8])
	switch {
	case kind == "plcL" && (key == "PlLd" || key == "SoLE"):
		if version != 3 {
			return fmt.Errorf("placed layer version %d is not 3", version)
		}
		pos, err := psdCheckPlacedHeader(blk, st)
		if err != nil {
			return err
		}
		return psdCheckDescriptor(blk, pos, psdWarpKeys, st)
	case kind == "soLD" && (key == "SoLd" || key == "SoLE"):
		if version != 4 && version != 5 {
			return fmt.Errorf("smart object version %d is not 4 or 5", version)
		}
		return psdCheckDescriptor(blk, 8, psdSoLdKeys, st)
	}
	return fmt.Errorf("%s block with kind %q is not a layout this cleaner checks", key, kind)
}

// psdCheckPlacedHeader validates a plcL header: the Pascal ID (GUID, 36 bytes), the
// four integers, the eight transform doubles (finite) and the warp version (0).
// It returns the offset of the warp descriptor.
func psdCheckPlacedHeader(blk []byte, st *psdSmartState) (int, error) {
	if len(blk) < 9 {
		return 0, fmt.Errorf("placed layer ID is truncated")
	}
	n := int(blk[8])
	if n != 36 || 9+n > len(blk) {
		return 0, smartRefusal{msg: fmt.Sprintf("placed layer ID has length %d, not a 36-character GUID", n)}
	}
	id := string(blk[9 : 9+n])
	if !psdIsGUID(id) {
		return 0, smartRefusal{msg: fmt.Sprintf("placed layer ID %q is not a GUID", id)}
	}
	st.ids = append(st.ids, id)
	pos := 9 + n
	if pos+16+64+4 > len(blk) {
		return 0, fmt.Errorf("placed layer header is truncated")
	}
	pos += 16 // page, total pages, anti-alias, layer type
	for i := 0; i < 8; i++ {
		v := math.Float64frombits(binary.BigEndian.Uint64(blk[pos+8*i:]))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, smartRefusal{msg: "placed layer transform has a number that is not finite"}
		}
	}
	pos += 64
	if warpVer := binary.BigEndian.Uint32(blk[pos : pos+4]); warpVer != 0 {
		return 0, fmt.Errorf("placed layer warp version %d is not 0", warpVer)
	}
	return pos + 4, nil
}

// psdCheckDescriptor checks a version-16 descriptor at pos. The top-level keys must
// be in top; the block must end at the descriptor, except for zero padding.
func psdCheckDescriptor(blk []byte, pos int, top map[string]bool, st *psdSmartState) error {
	if pos < 0 || pos+4 > len(blk) {
		return fmt.Errorf("descriptor is outside the data")
	}
	if binary.BigEndian.Uint32(blk[pos:pos+4]) != 16 {
		return fmt.Errorf("descriptor version is not 16")
	}
	end, err := psdCheckBody(blk, pos+4, 0, top, st)
	if err != nil {
		return err
	}
	for _, b := range blk[end:] {
		if b != 0 {
			return fmt.Errorf("%w: block has data after its descriptor", ErrMalformed)
		}
	}
	return nil
}

// psdCheckBody checks a descriptor body (name, class and items) at pos, the way
// psdWalkBody walks it. allowed lists the keys of this body's items.
func psdCheckBody(b []byte, pos, depth int, allowed map[string]bool, st *psdSmartState) (int, error) {
	if depth > psdDescMaxDepth {
		return 0, fmt.Errorf("descriptors nested deeper than %d", psdDescMaxDepth)
	}
	pos, err := psdSkipUnicode(b, pos)
	if err != nil {
		return 0, err
	}
	pos, err = psdSkipKey(b, pos)
	if err != nil {
		return 0, err
	}
	if pos+4 > len(b) {
		return 0, fmt.Errorf("item count is outside the data")
	}
	count := binary.BigEndian.Uint32(b[pos : pos+4])
	pos += 4
	for i := uint32(0); i < count; i++ {
		keyStart := pos
		pos, err = psdSkipKey(b, pos)
		if err != nil {
			return 0, err
		}
		key := psdKeyText(b, keyStart)
		if !allowed[key] {
			return 0, smartRefusal{msg: fmt.Sprintf("descriptor key %q is not on the allow-list", key)}
		}
		pos, err = psdCheckValue(b, pos, depth+1, key, st)
		if err != nil {
			return 0, err
		}
	}
	return pos, nil
}

// psdCheckValue checks one value of the key at pos and returns the offset after it.
// key is the key the value sits under; it selects the allow-list of a nested
// descriptor.
func psdCheckValue(b []byte, pos, depth int, key string, st *psdSmartState) (int, error) {
	if depth > psdDescMaxDepth {
		return 0, fmt.Errorf("descriptors nested deeper than %d", psdDescMaxDepth)
	}
	if pos < 0 || pos+4 > len(b) {
		return 0, fmt.Errorf("type code is outside the data")
	}
	code := string(b[pos : pos+4])
	if !psdSmartValueTypes[code] {
		return 0, smartRefusal{msg: fmt.Sprintf("value type %q of key %q is not on the allow-list", code, key)}
	}
	pos += 4
	switch code {
	case "TEXT":
		return psdCheckText(b, pos, key, st)
	case "long", "bool", "enum":
		return psdCheckFixedOrEnum(b, pos, code)
	case "doub":
		return psdCheckFinite(b, pos, 8)
	case "UntF":
		return psdCheckFinite(b, pos+4, 8) // unit, then the value
	case "UnFl":
		if pos+8 > len(b) {
			return 0, fmt.Errorf("unit float header is truncated")
		}
		n := uint64(binary.BigEndian.Uint32(b[pos+4 : pos+8])) // after the four-byte unit key
		pos += 8
		if n > uint64(len(b)-pos)/8 {
			return 0, fmt.Errorf("unit floats run past the data")
		}
		for i := uint64(0); i < n; i++ {
			if _, err := psdCheckFinite(b, pos+int(i)*8, 8); err != nil {
				return 0, err
			}
		}
		return pos + int(n)*8, nil
	case "VlLs":
		if pos+4 > len(b) {
			return 0, fmt.Errorf("list count is truncated")
		}
		n := binary.BigEndian.Uint32(b[pos : pos+4])
		pos += 4
		for i := uint32(0); i < n; i++ {
			var err error
			pos, err = psdCheckValue(b, pos, depth+1, key, st)
			if err != nil {
				return 0, err
			}
		}
		return pos, nil
	case "Objc":
		return psdCheckBody(b, pos, depth+1, psdSmartChildKeys[key], st)
	case "ObAr":
		if pos+4 > len(b) {
			return 0, fmt.Errorf("object array count is truncated")
		}
		return psdCheckBody(b, pos+4, depth+1, psdSmartChildKeys[key], st)
	}
	return 0, fmt.Errorf("value type %q is not handled", code)
}

// psdCheckText checks a text value: non-empty, a GUID once one trailing NUL is
// removed. The text is recorded as a kept ID when it is the value of Idnt or placed.
func psdCheckText(b []byte, pos int, key string, st *psdSmartState) (int, error) {
	end, err := psdSkipUnicode(b, pos)
	if err != nil {
		return 0, err
	}
	n := int(binary.BigEndian.Uint32(b[pos : pos+4]))
	// Text is ASCII for a GUID: a unit above 127 cannot be part of one, so the
	// loop stops there and the value is refused below.
	text := make([]byte, 0, n)
	for i := 0; i < n; i++ {
		u := binary.BigEndian.Uint16(b[pos+4+2*i:])
		if u > 127 {
			text = append(text, '?')
			continue
		}
		text = append(text, byte(u))
	}
	if len(text) > 0 && text[len(text)-1] == 0 {
		text = text[:len(text)-1]
	}
	if !psdIsGUID(string(text)) {
		return 0, smartRefusal{msg: fmt.Sprintf("text value of key %q is not a GUID", key)}
	}
	if key == "Idnt" || key == "placed" {
		st.ids = append(st.ids, string(text))
	}
	return end, nil
}

// psdCheckFixedOrEnum checks a LONG, BOOL or ENUM value. An enum is two keys.
func psdCheckFixedOrEnum(b []byte, pos int, code string) (int, error) {
	switch code {
	case "long":
		if pos+4 > len(b) {
			return 0, fmt.Errorf("long value is truncated")
		}
		return pos + 4, nil
	case "bool":
		if pos+1 > len(b) {
			return 0, fmt.Errorf("bool value is truncated")
		}
		return pos + 1, nil
	}
	end, err := psdSkipKey(b, pos)
	if err != nil {
		return 0, err
	}
	return psdSkipKey(b, end)
}

// psdCheckFinite checks the eight-byte float at pos (of size n) and returns the offset after it.
func psdCheckFinite(b []byte, pos, n int) (int, error) {
	if pos < 0 || pos+n > len(b) {
		return 0, fmt.Errorf("number is truncated")
	}
	v := math.Float64frombits(binary.BigEndian.Uint64(b[pos : pos+8]))
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, smartRefusal{msg: "a number in a smart object block is not finite"}
	}
	return pos + n, nil
}
