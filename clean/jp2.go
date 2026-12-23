package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// JPEG 2000 file format (JP2, ISO/IEC 15444-1 Annex I). The file is a sequence of
// boxes: a 4-byte length (1 means an 8-byte length follows; 0 means the box runs
// to the end of the file), a 4-byte type, then the body. The cleaner keeps an
// allow-list of boxes and rebuilds the file from them. JPX files (the 'jpx '
// brand, or the JPX-only boxes) are refused: their layers and compositing are not
// covered by this allow-list.

// jp2XMPUUID is the extended type of the XMP uuid box written by Adobe and others.
var jp2XMPUUID = []byte{0xBE, 0x7A, 0xCF, 0xCB, 0x97, 0xA9, 0x42, 0xE8, 0x9C, 0x71, 0x99, 0x94, 0x91, 0xE3, 0xAF, 0xAC}

// jp2Box is one box: raw is the whole box with its header, body is what follows.
type jp2Box struct {
	typ  string
	raw  []byte
	body []byte
}

// parseJP2Boxes splits b into its boxes. A box that overruns b, or a header that
// is cut off, is malformed.
func parseJP2Boxes(j *job, b []byte) ([]jp2Box, error) {
	var out []jp2Box
	for p := 0; p < len(b); {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if len(b)-p < 8 {
			return nil, fmt.Errorf("%w: JPEG 2000 box header is cut off", ErrMalformed)
		}
		size := uint64(binary.BigEndian.Uint32(b[p:]))
		typ := string(b[p+4 : p+8])
		hdr := 8
		switch size {
		case 0:
			size = uint64(len(b) - p)
		case 1:
			if len(b)-p < 16 {
				return nil, fmt.Errorf("%w: JPEG 2000 extended box header is cut off", ErrMalformed)
			}
			size = binary.BigEndian.Uint64(b[p+8:])
			hdr = 16
		}
		if size < uint64(hdr) || size > uint64(len(b)-p) {
			return nil, fmt.Errorf("%w: JPEG 2000 box %q overruns the file", ErrMalformed, typ)
		}
		end := p + int(size)
		out = append(out, jp2Box{typ: typ, raw: b[p:end], body: b[p+hdr : end]})
		p = end
	}
	return out, nil
}

// makeJP2Box writes a box of type typ with a 4-byte length.
func makeJP2Box(typ string, body []byte) ([]byte, error) {
	n := len(body) + 8
	if n > 0xFFFFFFFF {
		return nil, fmt.Errorf("%w: JPEG 2000 box %q is too large to write", ErrLimit, typ)
	}
	out := make([]byte, 8, n)
	binary.BigEndian.PutUint32(out, uint32(n))
	copy(out[4:], typ)
	return append(out, body...), nil
}

// jp2Signature is the body of the first box, 'jP  ': CR LF 0x87 LF.
var jp2Signature = []byte{0x0D, 0x0A, 0x87, 0x0A}

// cleanJP2 rebuilds a JP2 file from its allow-listed boxes.
func cleanJP2(j *job, data []byte) ([]byte, error) {
	boxes, err := parseJP2Boxes(j, data)
	if err != nil {
		return nil, err
	}
	if len(boxes) < 3 || boxes[0].typ != "jP  " || !bytes.Equal(boxes[0].body, jp2Signature) {
		return nil, fmt.Errorf("%w: JPEG 2000 signature box missing or not first", ErrMalformed)
	}
	if err := jp2RefuseJPX(boxes); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	codestreams, headers := 0, 0
	for _, b := range boxes {
		switch b.typ {
		case "jP  ", "ftyp":
			out.Write(b.raw)
		case "jp2h":
			headers++
			body, err := cleanJP2Header(j, b.body)
			if err != nil {
				return nil, err
			}
			raw, err := makeJP2Box("jp2h", body)
			if err != nil {
				return nil, err
			}
			out.Write(raw)
		case "jp2c":
			codestreams++
			cs, err := cleanJ2KCodestream(j, b.body)
			if err != nil {
				return nil, err
			}
			raw, err := makeJP2Box("jp2c", cs)
			if err != nil {
				return nil, err
			}
			out.Write(raw)
		default:
			jp2DropBox(j, b, "")
		}
	}
	if codestreams != 1 {
		return nil, fmt.Errorf("%w: JPEG 2000 file has %d codestream boxes, want 1", ErrMalformed, codestreams)
	}
	if headers != 1 {
		return nil, fmt.Errorf("%w: JPEG 2000 file has %d header superboxes, want 1", ErrMalformed, headers)
	}
	return out.Bytes(), nil
}

// jp2RefuseJPX refuses a JPX file: its brand, a compatibility entry, or a box that
// only JPX defines.
func jp2RefuseJPX(boxes []jp2Box) error {
	for _, b := range boxes {
		switch b.typ {
		case "ftyp":
			if len(b.body) < 8 {
				return fmt.Errorf("%w: JPEG 2000 file type box is cut off", ErrMalformed)
			}
			if string(b.body[:4]) == "jpx " {
				return fmt.Errorf("%w: JPX (JPEG 2000 part 2) files are not supported", ErrUnsupported)
			}
			for p := 8; p+4 <= len(b.body); p += 4 {
				if string(b.body[p:p+4]) == "jpx " {
					return fmt.Errorf("%w: JPX (JPEG 2000 part 2) files are not supported", ErrUnsupported)
				}
			}
		case "jpch", "jplh", "cgrp":
			return fmt.Errorf("%w: JPX (JPEG 2000 part 2) box %q is not supported", ErrUnsupported, b.typ)
		}
	}
	return nil
}

// cleanJP2Header keeps the allow-listed boxes of the header superbox. The header
// needs an image header and at least one colour specification.
func cleanJP2Header(j *job, body []byte) ([]byte, error) {
	kids, err := parseJP2Boxes(j, body)
	if err != nil {
		return nil, err
	}
	var out []byte
	sawHeader, colours := false, 0
	for _, k := range kids {
		switch k.typ {
		case "ihdr":
			sawHeader = true
			out = append(out, k.raw...)
		case "bpcc", "pclr", "cmap", "cdef":
			out = append(out, k.raw...)
		case "colr":
			colr, ok, err := cleanJP2Colour(j, k)
			if err != nil {
				return nil, err
			}
			if ok {
				colours++
				out = append(out, colr...)
			}
		case "res ":
			raw, err := cleanJP2Resolution(j, k)
			if err != nil {
				return nil, err
			}
			out = append(out, raw...)
		default:
			jp2DropBox(j, k, "JPEG 2000 header ")
		}
	}
	if !sawHeader {
		return nil, fmt.Errorf("%w: JPEG 2000 header has no image header box", ErrMalformed)
	}
	if colours == 0 {
		return nil, fmt.Errorf("%w: JPEG 2000 header has no colour specification that can be kept", ErrUnsupported)
	}
	return out, nil
}

// cleanJP2Colour keeps a colour specification. An enumerated colour space is kept
// as it is. An ICC profile (methods 2 and 3) is cleaned with the ICC cleaner; a
// profile that cannot be cleaned is dropped, and the header then needs another
// colour specification. ok is false when the box is dropped.
func cleanJP2Colour(j *job, k jp2Box) ([]byte, bool, error) {
	if len(k.body) < 3 {
		return nil, false, fmt.Errorf("%w: JPEG 2000 colour specification is cut off", ErrMalformed)
	}
	switch k.body[0] {
	case 1:
		if len(k.body) < 7 {
			return nil, false, fmt.Errorf("%w: JPEG 2000 enumerated colour space is cut off", ErrMalformed)
		}
		return k.raw, true, nil
	case 2, 3:
		if j.opts.DropColorProfile {
			j.remove(KindColorProfile, "JPEG 2000 ICC profile (dropped by option)", 1)
			return nil, false, nil
		}
		scrubbed, ok := scrubICC(j, k.body[3:])
		if !ok {
			j.remove(KindColorProfile, "JPEG 2000 ICC profile could not be parsed (dropped)", 1)
			return nil, false, nil
		}
		j.keep(KindColorProfile, "JPEG 2000 ICC profile (identifying fields scrubbed)", 1)
		raw, err := makeJP2Box("colr", append(append([]byte(nil), k.body[:3]...), scrubbed...))
		return raw, err == nil, err
	}
	j.remove(KindUnknownBlock, "JPEG 2000 colour specification method not on the allow-list", 1)
	return nil, false, nil
}

// cleanJP2Resolution keeps the resolution superbox with its capture and display
// resolution boxes and drops anything else inside it.
func cleanJP2Resolution(j *job, k jp2Box) ([]byte, error) {
	kids, err := parseJP2Boxes(j, k.body)
	if err != nil {
		return nil, err
	}
	var out []byte
	for _, c := range kids {
		switch c.typ {
		case "resc", "resd":
			out = append(out, c.raw...)
		default:
			jp2DropBox(j, c, "JPEG 2000 resolution ")
		}
	}
	return makeJP2Box("res ", out)
}

// jp2DropBox removes a box that is not on the allow-list and reports it under the
// kind that matches its content. prefix names the place of the box in the report.
func jp2DropBox(j *job, b jp2Box, prefix string) {
	switch b.typ {
	case "xml ":
		j.remove(KindXMP, prefix+"JPEG 2000 XML box", 1)
	case "uuid":
		if len(b.body) >= 16 && bytes.Equal(b.body[:16], jp2XMPUUID) {
			j.remove(KindXMP, prefix+"JPEG 2000 XMP uuid box", 1)
		} else {
			j.remove(KindUnknownBlock, prefix+"JPEG 2000 uuid box", 1)
		}
	case "uinf":
		j.remove(KindUnknownBlock, prefix+"JPEG 2000 UUID info box", 1)
	case "ipr ":
		j.remove(KindProvenance, prefix+"JPEG 2000 intellectual property rights box", 1)
	case "asoc", "labl":
		j.remove(KindUnknownBlock, prefix+"JPEG 2000 association or label box", 1)
	case "free":
		j.remove(KindPadding, prefix+"JPEG 2000 free space box", 1)
	default:
		j.remove(KindUnknownBlock, prefix+"JPEG 2000 box "+fmt.Sprintf("%q", b.typ)+" (not on the allow-list)", 1)
	}
}
