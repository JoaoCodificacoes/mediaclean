package clean

import (
	"encoding/binary"
	"fmt"
)

// Linked files. A linked-file block (lnk2, lnk3, lnkD, lnkE) holds a file that a
// layer uses: embedded data (kind "liFD"), an external file (kind "liFE") or an
// alias (kind "liFA"). Embedded data is cleaned with its own cleaner through a
// child job, so the depth and size limits apply to it. The original file name,
// the creator code, the modification time, the open-file and content descriptors
// are removed. External and alias links name a path; their blocks are removed by
// the caller, which removes the path and reports it.
//
// The unique ID is kept. Smart-object descriptors refer to it, and rewriting
// those descriptors is not done.

// psdDescMaxDepth bounds the nesting of descriptors, so a hostile file cannot
// exhaust the stack.
const psdDescMaxDepth = 32

// psdIsEmbedded reports whether a linked-file record holds its data (kind liFD).
// External and alias links name a path. The caller removes those blocks, which
// removes the path, and reports the removal.
func psdIsEmbedded(rec []byte) bool {
	return len(rec) >= 4 && string(rec[0:4]) == "liFD"
}

// psdCleanLinked returns a linked-file record with its embedded data cleaned.
// rec is the block's data (after the tagged block header).
func psdCleanLinked(j *job, rec []byte, where string) ([]byte, error) {
	if len(rec) < 8 {
		return nil, fmt.Errorf("%w: %s linked file record is truncated", ErrMalformed, where)
	}
	if !psdIsEmbedded(rec) {
		return nil, fmt.Errorf("%w: %s linked file kind %q is not embedded data", ErrUnsupported, where, rec[0:4])
	}
	ver := binary.BigEndian.Uint32(rec[4:8])
	if ver < 2 || ver > 8 {
		return nil, fmt.Errorf("%w: %s linked file version %d", ErrUnsupported, where, ver)
	}
	pos := 8
	if pos >= len(rec) {
		return nil, fmt.Errorf("%w: %s linked file unique ID is truncated", ErrMalformed, where)
	}
	uuidEnd := pos + 1 + int(rec[pos])
	if uuidEnd > len(rec) {
		return nil, fmt.Errorf("%w: %s linked file unique ID runs past the record", ErrMalformed, where)
	}
	uuid := rec[pos:uuidEnd]
	pos = uuidEnd
	nameEnd, err := psdSkipUnicode(rec, pos)
	if err != nil {
		return nil, fmt.Errorf("%w: %s linked file name: %v", ErrMalformed, where, err)
	}
	if nameEnd > pos+4 {
		j.remove(KindUserData, where+" linked file name", 1)
	}
	pos = nameEnd
	if pos+21 > len(rec) {
		return nil, fmt.Errorf("%w: %s linked file header is truncated", ErrMalformed, where)
	}
	ftype := rec[pos : pos+4]
	if creator := rec[pos+4 : pos+8]; string(creator) != "\x00\x00\x00\x00" {
		j.remove(KindSoftware, where+" linked file creator code", 1)
	}
	dataLen := binary.BigEndian.Uint64(rec[pos+8 : pos+16])
	hasOpen := rec[pos+16] != 0
	pos += 17
	if hasOpen {
		n, err := psdSkipDescriptorBlock(rec[pos:], 0)
		if err != nil {
			return nil, fmt.Errorf("%w: %s open-file descriptor: %v", ErrMalformed, where, err)
		}
		pos += n
		j.remove(KindProvenance, where+" linked file open-file descriptor", 1)
	}
	if dataLen > uint64(len(rec)-pos) {
		return nil, fmt.Errorf("%w: %s linked file data runs past the record", ErrMalformed, where)
	}
	data := rec[pos : pos+int(dataLen)]
	pos += int(dataLen)

	childStart := pos
	if ver >= 5 {
		end, err := psdSkipUnicode(rec, pos)
		if err != nil {
			return nil, fmt.Errorf("%w: %s linked file child ID: %v", ErrMalformed, where, err)
		}
		pos = end
	}
	childEnd := pos
	if ver >= 6 {
		if pos+8 > len(rec) {
			return nil, fmt.Errorf("%w: %s linked file time is truncated", ErrMalformed, where)
		}
		if binary.BigEndian.Uint64(rec[pos:pos+8]) != 0 {
			j.remove(KindDates, where+" linked file modification time", 1)
		}
		pos += 8
	}
	lock := byte(0)
	if ver >= 7 {
		if pos+1 > len(rec) {
			return nil, fmt.Errorf("%w: %s linked file lock state is truncated", ErrMalformed, where)
		}
		lock = rec[pos]
		pos++
	}
	if ver >= 8 {
		n, err := psdSkipDescriptorBlock(rec[pos:], 0)
		if err != nil {
			return nil, fmt.Errorf("%w: %s content descriptor: %v", ErrMalformed, where, err)
		}
		pos += n
		j.remove(KindProvenance, where+" linked file content descriptor", 1)
	}
	for _, b := range rec[pos:] {
		if b != 0 {
			return nil, fmt.Errorf("%w: %s linked file has bytes after its fields", ErrMalformed, where)
		}
	}

	cleaned, sub, err := cleanEmbedded(j, data)
	if err != nil {
		return nil, fmt.Errorf("%w: %s embedded file is not supported: %v", ErrUnsupported, where, err)
	}
	j.absorb(sub)
	j.keep(KindStructure, where+" linked file unique ID kept (referenced by smart object descriptors)", 1)

	out := []byte("liFD")
	out = binary.BigEndian.AppendUint32(out, ver)
	out = append(out, uuid...)
	out = binary.BigEndian.AppendUint32(out, 0) // empty file name
	out = append(out, ftype...)
	out = append(out, 0, 0, 0, 0) // creator code removed
	out = binary.BigEndian.AppendUint64(out, uint64(len(cleaned)))
	out = append(out, 0) // no open-file descriptor
	out = append(out, cleaned...)
	if ver >= 5 {
		out = append(out, rec[childStart:childEnd]...)
	}
	if ver >= 6 {
		out = binary.BigEndian.AppendUint64(out, 0)
	}
	if ver >= 7 {
		out = append(out, lock)
	}
	if ver >= 8 {
		out = psdEmptyDescriptorBlock(out)
	}
	return out, nil
}

// psdEmptyDescriptorBlock appends a descriptor with no name, class or items.
func psdEmptyDescriptorBlock(b []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, 16)   // descriptor version
	b = binary.BigEndian.AppendUint32(b, 0)    // empty name
	b = binary.BigEndian.AppendUint32(b, 4)    // class key, four bytes
	b = append(b, 0, 0, 0, 0)                  // the class key
	return binary.BigEndian.AppendUint32(b, 0) // no items
}

// psdSkipUnicode returns the offset after the unicode string at pos.
func psdSkipUnicode(b []byte, pos int) (int, error) {
	if pos < 0 || pos+4 > len(b) {
		return 0, fmt.Errorf("string length is outside the data")
	}
	n := uint64(binary.BigEndian.Uint32(b[pos : pos+4]))
	if n > uint64(len(b)-pos-4)/2 {
		return 0, fmt.Errorf("string runs past the data")
	}
	return pos + 4 + int(n)*2, nil
}

// psdSkipKey returns the offset after a descriptor key: a length, then the key
// bytes. A zero length means a four-byte key.
func psdSkipKey(b []byte, pos int) (int, error) {
	if pos < 0 || pos+4 > len(b) {
		return 0, fmt.Errorf("key length is outside the data")
	}
	n := int(binary.BigEndian.Uint32(b[pos : pos+4]))
	if n == 0 {
		n = 4
	}
	if n < 0 || n > len(b)-pos-4 {
		return 0, fmt.Errorf("key runs past the data")
	}
	return pos + 4 + n, nil
}

// psdSkipDescriptorBlock returns the length of a top-level descriptor: a version
// (16) followed by the body.
func psdSkipDescriptorBlock(b []byte, depth int) (int, error) {
	if len(b) < 4 {
		return 0, fmt.Errorf("descriptor is truncated")
	}
	if binary.BigEndian.Uint32(b[0:4]) != 16 {
		return 0, fmt.Errorf("descriptor version is not 16")
	}
	end, err := psdSkipBody(b, 4, depth)
	return end, err
}

// psdSkipBody returns the offset after a descriptor body at pos: a name, a class
// key, and the items, each a key, a type code and a value.
func psdSkipBody(b []byte, pos, depth int) (int, error) {
	return psdWalkBody(b, pos, depth, nil)
}

// psdWalkBody is psdSkipBody. When visit is not nil it is called with the key of
// each top-level item (depth 0), in order, so a caller can check the key names.
func psdWalkBody(b []byte, pos, depth int, visit func(key string)) (int, error) {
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
		if visit != nil && depth == 0 {
			visit(psdKeyText(b, keyStart))
		}
		pos, err = psdSkipValue(b, pos, depth+1)
		if err != nil {
			return 0, err
		}
	}
	return pos, nil
}

// psdKeyText returns the key at pos, which psdSkipKey has already checked.
func psdKeyText(b []byte, pos int) string {
	n := int(binary.BigEndian.Uint32(b[pos : pos+4]))
	if n == 0 {
		n = 4
	}
	return string(b[pos+4 : pos+4+n])
}

// psdSkipValue returns the offset after a value of the type code at pos.
func psdSkipValue(b []byte, pos, depth int) (int, error) {
	if depth > psdDescMaxDepth {
		return 0, fmt.Errorf("descriptors nested deeper than %d", psdDescMaxDepth)
	}
	if pos < 0 || pos+4 > len(b) {
		return 0, fmt.Errorf("type code is outside the data")
	}
	code := string(b[pos : pos+4])
	pos += 4
	fixed := func(n int) (int, error) {
		if pos+n > len(b) {
			return 0, fmt.Errorf("%s value is truncated", code)
		}
		return pos + n, nil
	}
	switch code {
	case "obj ": // reference: a count, then typed references
		if pos+4 > len(b) {
			return 0, fmt.Errorf("reference count is truncated")
		}
		count := binary.BigEndian.Uint32(b[pos : pos+4])
		pos += 4
		for i := uint32(0); i < count; i++ {
			var err error
			pos, err = psdSkipReference(b, pos, depth+1)
			if err != nil {
				return 0, err
			}
		}
		return pos, nil
	case "VlLs": // list: a count, then typed values
		if pos+4 > len(b) {
			return 0, fmt.Errorf("list count is truncated")
		}
		count := binary.BigEndian.Uint32(b[pos : pos+4])
		pos += 4
		for i := uint32(0); i < count; i++ {
			var err error
			pos, err = psdSkipValue(b, pos, depth+1)
			if err != nil {
				return 0, err
			}
		}
		return pos, nil
	case "Objc", "GlbO": // descriptor without its version
		return psdSkipBody(b, pos, depth+1)
	case "ObAr": // object array: a count, then a descriptor body
		pos, err := fixed(4)
		if err != nil {
			return 0, err
		}
		return psdSkipBody(b, pos, depth+1)
	case "doub", "comp":
		return fixed(8)
	case "UntF":
		return fixed(12)
	case "UnFl":
		end, err := fixed(8)
		if err != nil {
			return 0, err
		}
		n := uint64(binary.BigEndian.Uint32(b[end-4 : end]))
		if n > uint64(len(b)-end)/8 {
			return 0, fmt.Errorf("unit floats run past the data")
		}
		return end + int(n)*8, nil
	case "long", "Idnt", "indx":
		return fixed(4)
	case "bool":
		return fixed(1)
	case "TEXT":
		return psdSkipUnicode(b, pos)
	case "type", "GlbC", "Clss": // class: a name and a class key
		end, err := psdSkipUnicode(b, pos)
		if err != nil {
			return 0, err
		}
		return psdSkipKey(b, end)
	case "enum": // enumerated: a type key and a value key
		end, err := psdSkipKey(b, pos)
		if err != nil {
			return 0, err
		}
		return psdSkipKey(b, end)
	case "alis", "tdta", "Pth ": // raw data with a four-byte length
		if pos+4 > len(b) {
			return 0, fmt.Errorf("%s length is truncated", code)
		}
		n := uint64(binary.BigEndian.Uint32(b[pos : pos+4]))
		if n > uint64(len(b)-pos-4) {
			return 0, fmt.Errorf("%s data runs past the data", code)
		}
		return pos + 4 + int(n), nil
	}
	return 0, fmt.Errorf("descriptor value type %q is not known", code)
}

// psdSkipReference returns the offset after one typed reference item.
func psdSkipReference(b []byte, pos, depth int) (int, error) {
	if pos+4 > len(b) {
		return 0, fmt.Errorf("reference type is truncated")
	}
	code := string(b[pos : pos+4])
	pos += 4
	switch code {
	case "prop": // property: a name, a class key and a key
		end, err := psdSkipUnicode(b, pos)
		if err != nil {
			return 0, err
		}
		end, err = psdSkipKey(b, end)
		if err != nil {
			return 0, err
		}
		return psdSkipKey(b, end)
	case "Clss": // class
		end, err := psdSkipUnicode(b, pos)
		if err != nil {
			return 0, err
		}
		return psdSkipKey(b, end)
	case "Enmr": // enumerated reference: a name, a class key, a type key, a value key
		end, err := psdSkipUnicode(b, pos)
		if err != nil {
			return 0, err
		}
		for k := 0; k < 3; k++ {
			end, err = psdSkipKey(b, end)
			if err != nil {
				return 0, err
			}
		}
		return end, nil
	case "rele", "name":
		end, err := psdSkipUnicode(b, pos)
		if err != nil {
			return 0, err
		}
		end, err = psdSkipKey(b, end)
		if err != nil {
			return 0, err
		}
		if code == "name" {
			return psdSkipUnicode(b, end)
		}
		if end+4 > len(b) {
			return 0, fmt.Errorf("offset is truncated")
		}
		return end + 4, nil
	case "Idnt", "indx":
		if pos+4 > len(b) {
			return 0, fmt.Errorf("%s is truncated", code)
		}
		return pos + 4, nil
	}
	return 0, fmt.Errorf("reference type %q is not known", code)
}
