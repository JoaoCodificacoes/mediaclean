package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// JPEG XL files come in two forms. A naked codestream starts with FF 0A and is
// kept as it is after the header check. A container starts with the 'JXL '
// signature box and carries the codestream in 'jxlc', or split across 'jxlp'
// boxes. The container is rebuilt from an allow-list: the signature, 'ftyp' and
// 'jxll' are kept, the codestream is written once as 'jxlc', and everything else
// (Exif, xml, jumb, brob, jbrd and unknown boxes) is dropped and listed.

// jxlSignatureBox is the whole 'JXL ' signature box: length 12, CR LF 0x87 LF.
var jxlSignatureBox = []byte("\x00\x00\x00\x0cJXL \x0d\x0a\x87\x0a")

// jxlSignatureBody is the body of the 'JXL ' box.
var jxlSignatureBody = []byte{0x0D, 0x0A, 0x87, 0x0A}

// jxlNakedSignature starts a bare codestream.
var jxlNakedSignature = []byte{0xFF, 0x0A}

// cleanJXL cleans a naked codestream or a container.
func cleanJXL(j *job, data []byte) ([]byte, error) {
	if !bytes.HasPrefix(data, jxlSignatureBox) {
		end, err := jxlWalk(data)
		if err != nil {
			return nil, err
		}
		j.keep(KindStructure, "JPEG XL codestream frames and table of contents checked", 1)
		jxlRemoveTrailing(j, len(data)-end)
		return append([]byte(nil), data[:end]...), nil
	}
	return cleanJXLContainer(j, data)
}

// jxlRemoveTrailing lists the bytes that follow the last frame of a codestream.
// They belong to no frame, so they are dropped.
func jxlRemoveTrailing(j *job, n int) {
	if n > 0 {
		j.remove(KindTrailing, "bytes after the last JPEG XL frame", n)
	}
}

// cleanJXLContainer rebuilds a JPEG XL container from its allow-listed boxes.
func cleanJXLContainer(j *job, data []byte) ([]byte, error) {
	boxes, err := parseJP2Boxes(j, data)
	if err != nil {
		return nil, err
	}
	if len(boxes) == 0 || boxes[0].typ != "JXL " || !bytes.Equal(boxes[0].body, jxlSignatureBody) {
		return nil, fmt.Errorf("%w: JPEG XL signature box is missing", ErrMalformed)
	}
	out := [][]byte{boxes[0].raw}
	var codestream []byte
	codestreamAt := -1
	haveJXLC, haveJXLP, lastPart := false, false, false
	var nextPart uint32
	for _, b := range boxes[1:] {
		if err := j.tick(); err != nil {
			return nil, err
		}
		switch b.typ {
		case "ftyp", "jxll":
			out = append(out, b.raw)
		case "jxlc":
			if haveJXLC || haveJXLP {
				return nil, fmt.Errorf("%w: JPEG XL codestream is given more than once", ErrMalformed)
			}
			haveJXLC = true
			codestream = b.body
			codestreamAt = len(out)
			out = append(out, nil)
		case "jxlp":
			if haveJXLC || lastPart {
				return nil, fmt.Errorf("%w: JPEG XL codestream parts are out of order", ErrMalformed)
			}
			if len(b.body) < 4 {
				return nil, fmt.Errorf("%w: JPEG XL codestream part is cut off", ErrMalformed)
			}
			idx := binary.BigEndian.Uint32(b.body)
			lastPart = idx&0x80000000 != 0
			if idx&^uint32(0x80000000) != nextPart {
				return nil, fmt.Errorf("%w: JPEG XL codestream part %d is out of order", ErrMalformed, idx&^uint32(0x80000000))
			}
			nextPart++
			haveJXLP = true
			if codestreamAt < 0 {
				codestreamAt = len(out)
				out = append(out, nil)
			}
			codestream = append(codestream, b.body[4:]...)
		case "xml ":
			j.remove(KindXMP, "JPEG XL xml box", 1)
		case "Exif":
			j.remove(KindUnknownBlock, "JPEG XL Exif box", 1)
		case "jumb":
			j.remove(KindUnknownBlock, "JPEG XL JUMBF box", 1)
		case "brob":
			j.remove(KindUnknownBlock, "JPEG XL brotli-compressed box", 1)
		case "jbrd":
			j.remove(KindUnknownBlock, "JPEG XL JPEG reconstruction box (may hold the original JPEG APP and COM segments)", 1)
		default:
			j.remove(KindUnknownBlock, fmt.Sprintf("JPEG XL box %q", b.typ), 1)
		}
	}
	if !haveJXLC && !haveJXLP {
		return nil, fmt.Errorf("%w: JPEG XL container has no codestream", ErrMalformed)
	}
	if haveJXLP && !lastPart {
		return nil, fmt.Errorf("%w: JPEG XL codestream parts end before the last part", ErrMalformed)
	}
	if !bytes.HasPrefix(codestream, jxlNakedSignature) {
		return nil, fmt.Errorf("%w: JPEG XL codestream signature is missing", ErrMalformed)
	}
	end, err := jxlWalk(codestream)
	if err != nil {
		return nil, err
	}
	j.keep(KindStructure, "JPEG XL codestream frames and table of contents checked", 1)
	jxlRemoveTrailing(j, len(codestream)-end)
	codestream = codestream[:end]
	box, err := makeJP2Box("jxlc", codestream)
	if err != nil {
		return nil, err
	}
	out[codestreamAt] = box
	return bytes.Join(out, nil), nil
}
