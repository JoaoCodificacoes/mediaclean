package clean

import (
	"encoding/binary"
	"fmt"
)

// Smart objects and placed layers. Four tagged blocks refer to a file or carry a
// placed transform: PlLd and SoLE (placed-layer data: kind "plcL", version 3, a
// unique ID, the page numbers, a transform, then a warp descriptor), SoLd (smart
// object data: kind "soLD", version 4 or 5, then a descriptor with the unique ID
// and the transform) and CgEd (a content generator descriptor, used by adjustment
// and fill layers).
//
// The file a smart object shows is a linked-file block of the same layer, which
// is cleaned by psdCleanLinked. The descriptors name no file, path, creator or
// time in the corpus; a block is kept only when every top-level descriptor key is
// on its allow-list below. An unknown key refuses the file, which is the
// fail-closed rule. Nested values are copied unchanged.

// psdSmartKeys are the tagged blocks checked by psdCheckSmart.
var psdSmartKeys = keySet([]string{"PlLd", "SoLE", "SoLd", "CgEd"})

// psdWarpKeys are the top-level keys of a placed-layer warp descriptor.
var psdWarpKeys = keySet([]string{
	"warpStyle", "warpValue", "warpPerspective", "warpPerspectiveOther",
	"warpRotate", "bounds", "uOrder", "vOrder", "customEnvelopeWarp",
})

// psdSoLdKeys are the top-level keys of a smart object descriptor. Idnt and
// placed are the unique IDs that match the linked file; they are kept and listed.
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

// psdDescriptorAt checks the version-16 descriptor at pos and returns its
// top-level keys and the offset after it.
func psdDescriptorAt(b []byte, pos int) ([]string, int, error) {
	if pos < 0 || pos+4 > len(b) {
		return nil, 0, fmt.Errorf("descriptor is outside the data")
	}
	if binary.BigEndian.Uint32(b[pos:pos+4]) != 16 {
		return nil, 0, fmt.Errorf("descriptor version is not 16")
	}
	var keys []string
	end, err := psdWalkBody(b, pos+4, 0, func(key string) { keys = append(keys, key) })
	if err != nil {
		return nil, 0, err
	}
	return keys, end, nil
}

// psdSmartDescriptor locates the descriptor of a smart-object block and returns
// its top-level keys and the allow-list for them.
func psdSmartDescriptor(key string, blk []byte) ([]string, map[string]bool, int, error) {
	if key == "CgEd" {
		keys, end, err := psdDescriptorAt(blk, 0)
		return keys, psdCgEdKeys, end, err
	}
	if len(blk) < 8 {
		return nil, nil, 0, fmt.Errorf("block is shorter than its header")
	}
	kind, version := string(blk[0:4]), binary.BigEndian.Uint32(blk[4:8])
	switch {
	case kind == "plcL" && (key == "PlLd" || key == "SoLE"):
		if version != 3 {
			return nil, nil, 0, fmt.Errorf("placed layer version %d is not 3", version)
		}
		if len(blk) < 9 {
			return nil, nil, 0, fmt.Errorf("placed layer unique ID is truncated")
		}
		pos := 8 + 1 + int(blk[8]) // Pascal unique ID
		pos += 16 + 64             // page, total pages, anti-alias, type, transform
		pos += 4                   // warp version (0 in the corpus)
		keys, end, err := psdDescriptorAt(blk, pos)
		return keys, psdWarpKeys, end, err
	case kind == "soLD" && (key == "SoLd" || key == "SoLE"):
		if version != 4 && version != 5 {
			return nil, nil, 0, fmt.Errorf("smart object version %d is not 4 or 5", version)
		}
		keys, end, err := psdDescriptorAt(blk, 8)
		return keys, psdSoLdKeys, end, err
	}
	return nil, nil, 0, fmt.Errorf("%s block with kind %q is not a layout this cleaner checks", key, kind)
}

// psdCheckSmart checks a smart-object block and its descriptor. It returns an
// error when the block cannot be checked or has a key that is not on the
// allow-list. Otherwise it records the kept unique IDs and returns nil; the
// caller keeps the block unchanged.
func psdCheckSmart(j *job, key string, blk []byte, where string) error {
	keys, allowed, end, err := psdSmartDescriptor(key, blk)
	if err != nil {
		return fmt.Errorf("%w: %s %s block cannot be checked: %v", ErrUnsupported, where, key, err)
	}
	for _, k := range keys {
		if !allowed[k] {
			return fmt.Errorf("%w: %s %s descriptor key %q is not on the allow-list", ErrUnsupported, where, key, k)
		}
	}
	for _, b := range blk[end:] {
		if b != 0 {
			return fmt.Errorf("%w: %s %s block has data after its descriptor", ErrMalformed, where, key)
		}
	}
	j.keep(KindStructure, fmt.Sprintf("%s %s smart object descriptor (%d keys checked)", where, key, len(keys)), 1)
	return nil
}
