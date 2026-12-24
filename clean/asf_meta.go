package clean

import (
	"encoding/binary"
	"fmt"
)

// ASF descriptive records are kept only when they change how a player shows or
// plays the file: the pixel aspect ratio, the variable bit rate flag and the
// loudness levels of the WMA dynamic range control. Every other record is
// dropped and listed. Names and value types are fixed; a value outside its range
// or width is dropped.

// asfKeepNumeric lists the numeric records kept, with the width of their value
// for each ASF value type (2 BOOL, 3 DWORD, 4 QWORD, 5 WORD).
var asfKeepNumeric = map[string]bool{
	"AspectRatioX":              true,
	"AspectRatioY":              true,
	"IsVBR":                     true,
	"WM/WMADRCPeakReference":    true,
	"WM/WMADRCPeakTarget":       true,
	"WM/WMADRCAverageReference": true,
	"WM/WMADRCAverageTarget":    true,
}

// asfKeepText lists the text records kept, each with the only values it may
// hold. The conformance template names a profile a player checks.
var asfKeepText = map[string][]string{
	"DeviceConformanceTemplate": {"MP@LL", "MP@ML", "MP@HL", "MP@H14", "MP@L3", "SP@ML", "SP@L1", "SP@L2", "SP@L3"},
}

// asfValueWidth is the byte width of a numeric ASF value of the given type, or 0.
func asfValueWidth(t uint64) int {
	switch t {
	case 2, 3:
		return 4
	case 4:
		return 8
	case 5:
		return 2
	}
	return 0
}

// asfUTF16 decodes a UTF-16LE value to ASCII and drops the terminating NUL.
// Characters outside ASCII become '?', which no kept name or value contains.
func asfUTF16(b []byte) string {
	out := make([]byte, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i : i+2])
		if c == 0 {
			break
		}
		if c < 0x80 {
			out = append(out, byte(c))
		} else {
			out = append(out, '?')
		}
	}
	return string(out)
}

// asfRecordAllowed reports whether a record with this name, type and value is one
// of the kept playback values.
func asfRecordAllowed(name string, typ uint64, val []byte) bool {
	if w := asfValueWidth(typ); w > 0 {
		if !asfKeepNumeric[name] || len(val) != w {
			return false
		}
		v, _ := asfReadUint(val, 0, w)
		switch name {
		case "AspectRatioX", "AspectRatioY":
			return v >= 1 && v <= 65535
		case "IsVBR":
			return v <= 1
		}
		return true
	}
	if typ != 0 {
		return false
	}
	allowed, ok := asfKeepText[name]
	if !ok {
		return false
	}
	s := asfUTF16(val)
	for _, a := range allowed {
		if s == a {
			return true
		}
	}
	return false
}

// asfKeepRecords rebuilds a metadata object (lib false) or a metadata library
// object (lib true) with only the allowed records. It returns nothing when no
// record is kept. Each record is a reserved or language word, a stream number,
// a name length, a value type, a value length, the name and the value.
func asfKeepRecords(j *job, child []byte, lib bool) ([]byte, error) {
	if len(child) < 26 {
		return nil, fmt.Errorf("%w: ASF metadata object too short", ErrMalformed)
	}
	n, _ := asfReadUint(child, 24, 2)
	p := 26
	var recs []byte
	kept := uint64(0)
	for i := uint64(0); i < n; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if p+12 > len(child) {
			return nil, fmt.Errorf("%w: ASF metadata record runs past the object", ErrMalformed)
		}
		nl, _ := asfReadUint(child, p+4, 2)
		typ, _ := asfReadUint(child, p+6, 2)
		dl, _ := asfReadUint(child, p+8, 4)
		start := p + 12
		end := start + int(nl) + int(dl)
		if int(nl)+int(dl) < 0 || end > len(child) || end < start {
			return nil, fmt.Errorf("%w: ASF metadata record runs past the object", ErrMalformed)
		}
		name := asfUTF16(child[start : start+int(nl)])
		val := child[start+int(nl) : end]
		if asfRecordAllowed(name, typ, val) {
			recs = append(recs, child[p:end]...)
			kept++
			j.keep(KindStructure, fmt.Sprintf("ASF %s record %q kept (playback value)", map[bool]string{false: "metadata", true: "metadata library"}[lib], name), 1)
		} else {
			j.remove(KindTags, fmt.Sprintf("ASF %s record %q", map[bool]string{false: "metadata", true: "metadata library"}[lib], name), 1)
		}
		p = end
	}
	if p != len(child) {
		return nil, fmt.Errorf("%w: ASF metadata object has bytes after its records", ErrMalformed)
	}
	if kept == 0 {
		return nil, nil
	}
	out := append([]byte(nil), child[:24]...)
	out = binary.LittleEndian.AppendUint16(out, uint16(kept))
	out = append(out, recs...)
	binary.LittleEndian.PutUint64(out[16:24], uint64(len(out)))
	return out, nil
}

// asfKeepExtended rebuilds an extended content description object with only the
// allowed records. Each record is a name length, the name, a value type, a value
// length and the value. It returns nothing when no record is kept.
func asfKeepExtended(j *job, child []byte) ([]byte, error) {
	if len(child) < 26 {
		return nil, fmt.Errorf("%w: ASF extended content description too short", ErrMalformed)
	}
	n, _ := asfReadUint(child, 24, 2)
	p := 26
	var recs []byte
	kept := uint64(0)
	for i := uint64(0); i < n; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		nl, ok := asfReadUint(child, p, 2)
		if !ok || p+2+int(nl)+4 > len(child) {
			return nil, fmt.Errorf("%w: ASF extended content record runs past the object", ErrMalformed)
		}
		name := asfUTF16(child[p+2 : p+2+int(nl)])
		q := p + 2 + int(nl)
		typ, _ := asfReadUint(child, q, 2)
		vl, _ := asfReadUint(child, q+2, 2)
		start := q + 4
		end := start + int(vl)
		if end > len(child) {
			return nil, fmt.Errorf("%w: ASF extended content value runs past the object", ErrMalformed)
		}
		val := child[start:end]
		if asfRecordAllowed(name, typ, val) {
			recs = append(recs, child[p:end]...)
			kept++
			j.keep(KindStructure, fmt.Sprintf("ASF extended content description %q kept (playback value)", name), 1)
		} else {
			j.remove(KindTags, fmt.Sprintf("ASF extended content description %q", name), 1)
		}
		p = end
	}
	if p != len(child) {
		return nil, fmt.Errorf("%w: ASF extended content description has bytes after its records", ErrMalformed)
	}
	if kept == 0 {
		return nil, nil
	}
	out := append([]byte(nil), child[:24]...)
	out = binary.LittleEndian.AppendUint16(out, uint16(kept))
	out = append(out, recs...)
	binary.LittleEndian.PutUint64(out[16:24], uint64(len(out)))
	return out, nil
}

// asfKeepLanguages keeps a language list only when every language name is an
// RFC 1766 style tag (letters and hyphens, at most ten characters). Extended
// stream properties refer to it by index, so a dropped list leaves the index at
// zero. It returns nothing when the list is dropped.
func asfKeepLanguages(j *job, child []byte) ([]byte, error) {
	if len(child) < 26 {
		return nil, fmt.Errorf("%w: ASF language list too short", ErrMalformed)
	}
	n, _ := asfReadUint(child, 24, 2)
	p := 26
	for i := uint64(0); i < n; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if p+1 > len(child) {
			return nil, fmt.Errorf("%w: ASF language entry runs past the object", ErrMalformed)
		}
		l := int(child[p])
		if p+1+2*l > len(child) {
			return nil, fmt.Errorf("%w: ASF language name runs past the object", ErrMalformed)
		}
		name := asfUTF16(child[p+1 : p+1+2*l])
		if len(name) < 2 || len(name) > 10 || !asfLanguageTag(name) {
			j.remove(KindTags, "ASF language list (names are not language tags)", 1)
			return nil, nil
		}
		p += 1 + 2*l
	}
	if p != len(child) {
		return nil, fmt.Errorf("%w: ASF language list has bytes after its entries", ErrMalformed)
	}
	j.keep(KindStructure, "ASF language list kept (language tags only)", int(n))
	return append([]byte(nil), child...), nil
}

// asfLanguageTag reports whether s has only ASCII letters and hyphens.
func asfLanguageTag(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-') {
			return false
		}
	}
	return true
}
