package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// cleanPNG keeps the chunks that draw the picture or animation and drops the
// rest. Every kept chunk is copied with its original bytes, so the pixel data
// (IDAT, fdAT) is unchanged. Text chunks, time, signatures and unknown ancillary
// chunks are removed. An eXIf chunk is listed and replaced by a rebuilt one that
// holds only the orientation. Each chunk's CRC is checked before anything is
// copied; a bad CRC is a malformed file.
func cleanPNG(j *job, data []byte) ([]byte, error) {
	if !bytes.HasPrefix(data, pngSignature) {
		return nil, fmt.Errorf("%w: missing PNG signature", ErrMalformed)
	}
	out := make([]byte, 0, len(data))
	out = append(out, pngSignature...)
	pos := len(pngSignature)
	sawHeader, sawData, sawEnd, exifDone, iccDone := false, false, false, false, false
	first := true
	for !sawEnd {
		if err := j.tick(); err != nil {
			return nil, err
		}
		typ, body, next, err := readPNGChunk(data, pos)
		if err != nil {
			return nil, err
		}
		if first && typ != "IHDR" {
			return nil, fmt.Errorf("%w: PNG does not start with IHDR", ErrMalformed)
		}
		first = false
		pos = next
		switch typ {
		case "IHDR":
			if len(body) != 13 {
				return nil, fmt.Errorf("%w: bad IHDR length", ErrMalformed)
			}
			// The standard allows sides up to 2^31-1. Larger ones would also wrap the product.
			if be32(body, 0) > math.MaxInt32 || be32(body, 4) > math.MaxInt32 ||
				int64(be32(body, 0))*int64(be32(body, 4)) > j.opts.MaxPixels {
				return nil, fmt.Errorf("%w: PNG has more than %d pixels", ErrLimit, j.opts.MaxPixels)
			}
			sawHeader = true
			out = appendPNGChunk(out, typ, body)
		case "IDAT", "fdAT":
			if typ == "IDAT" && !sawData {
				sawData = true
				j.keep(KindStructure, "PNG picture data (kept as it is; not searched for hidden bytes)", 1)
			}
			out = appendPNGChunk(out, typ, body)
		case "IEND":
			sawEnd = true
			if len(body) > 0 {
				j.remove(KindTrailing, "inside the IEND chunk", len(body))
			}
			out = appendPNGChunk(out, typ, nil)
		case "eXIf":
			orient, err := tallyExif(j, body, "eXIf chunk")
			if err != nil {
				return nil, err
			}
			switch {
			case exifDone:
			case keepOrientation(orient):
				j.keep(KindOrientation, fmt.Sprintf("eXIf orientation %d, rebuilt as the only tag", orient), 1)
				out = appendPNGChunk(out, typ, exifOrientationOnly(orient))
			case orient != 0:
				j.remove(KindOrientation, "eXIf orientation 1 (normal), not needed", 1)
			}
			exifDone = true
		case "iCCP":
			if j.opts.DropColorProfile {
				j.remove(KindColorProfile, "iCCP colour profile (dropped by option)", 1)
				continue
			}
			if iccDone {
				// The standard allows one profile, and readers use the first.
				j.remove(KindColorProfile, "second iCCP colour profile", 1)
				continue
			}
			iccDone = true
			scrubbed, ok := scrubPNGProfile(j, body)
			if !ok {
				j.remove(KindColorProfile, "iCCP colour profile could not be parsed (dropped)", 1)
				continue
			}
			j.keep(KindColorProfile, "iCCP colour profile (identifying fields scrubbed)", 1)
			out = appendPNGChunk(out, typ, scrubbed)
		case "tEXt", "zTXt", "iTXt":
			removePNGText(j, typ, body)
		case "tIME":
			j.remove(KindDates, "tIME modification time", 1)
		case "dSIG":
			j.remove(KindSignature, "dSIG digital signature (invalid after cleaning)", 1)
		case "PLTE", "tRNS", "gAMA", "cHRM", "sRGB", "sBIT", "bKGD", "hIST", "acTL", "fcTL", "cICP", "mDCv", "cLLi":
			if size, fixed := pngChunkSize[typ]; fixed && len(body) != size || len(body) > 768 {
				if typ == "PLTE" || typ == "acTL" || typ == "fcTL" {
					return nil, fmt.Errorf("%w: PNG %s chunk has the wrong size", ErrMalformed, typ)
				}
				j.remove(KindUnknownBlock, "PNG "+typ+" chunk of the wrong size", 1)
				continue
			}
			out = appendPNGChunk(out, typ, body)
		case "pHYs":
			if len(body) != 9 {
				j.remove(KindUnknownBlock, "PNG pHYs chunk of the wrong size", 1)
				continue
			}
			j.keep(KindStructure, "pHYs physical pixel size", 1)
			out = appendPNGChunk(out, typ, body)
		default:
			if pngCritical(typ) {
				return nil, fmt.Errorf("%w: unknown critical PNG chunk", ErrUnsupported)
			}
			j.remove(KindUnknownBlock, "PNG ancillary chunk "+typ, 1)
		}
	}
	if !sawHeader || !sawData {
		return nil, fmt.Errorf("%w: PNG has no header or no image data", ErrMalformed)
	}
	if pos < len(data) {
		j.remove(KindTrailing, "after the IEND chunk", len(data)-pos)
	}
	return out, nil
}

// pngChunkSize holds the kept chunks whose size the standard fixes. The others hold at
// most a palette, 768 bytes.
var pngChunkSize = map[string]int{"gAMA": 4, "cHRM": 32, "sRGB": 1, "acTL": 8, "fcTL": 26, "cICP": 4, "mDCv": 24, "cLLi": 8}

// readPNGChunk reads one chunk at pos and checks its length and CRC. It returns
// the type, the data and the offset of the next chunk.
func readPNGChunk(data []byte, pos int) (string, []byte, int, error) {
	if pos > len(data)-12 {
		return "", nil, 0, fmt.Errorf("%w: truncated PNG chunk", ErrMalformed)
	}
	n := int(be32(data, pos))
	if n < 0 || n > len(data)-pos-12 {
		return "", nil, 0, fmt.Errorf("%w: PNG chunk length is wrong", ErrMalformed)
	}
	typ := string(data[pos+4 : pos+8])
	if !validPNGType(typ) {
		return "", nil, 0, fmt.Errorf("%w: bad PNG chunk type", ErrMalformed)
	}
	body := data[pos+8 : pos+8+n]
	want := be32(data, pos+8+n)
	got := checksumIEEE(data[pos+4 : pos+8+n])
	if got != want {
		return "", nil, 0, fmt.Errorf("%w: PNG chunk CRC does not match", ErrMalformed)
	}
	return typ, body, pos + 12 + n, nil
}

// appendPNGChunk writes one chunk with a freshly computed CRC.
func appendPNGChunk(out []byte, typ string, body []byte) []byte {
	out = binary.BigEndian.AppendUint32(out, uint32(len(body)))
	start := len(out)
	out = append(out, typ...)
	out = append(out, body...)
	return binary.BigEndian.AppendUint32(out, checksumIEEE(out[start:]))
}

// validPNGType checks the four letters of a chunk type: each must be an ASCII
// letter.
func validPNGType(t string) bool {
	for i := 0; i < 4; i++ {
		c := t[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// pngCritical reports whether a chunk type is critical: its first letter is
// upper case. A decoder must understand a critical chunk, so an unknown one
// makes the file unsupported rather than silently dropped.
func pngCritical(t string) bool {
	return t[0] >= 'A' && t[0] <= 'Z'
}

// removePNGText lists a text chunk. The keyword decides the kind: a camera or
// editor writes keywords such as Author, Software or XML:com.adobe.xmp.
func removePNGText(j *job, typ string, body []byte) {
	keyword := body
	if i := bytes.IndexByte(body, 0); i >= 0 {
		keyword = body[:i]
	}
	kind := KindComment
	switch string(keyword) {
	case "XML:com.adobe.xmp":
		kind = KindXMP
	case "Author", "Copyright":
		kind = KindAuthor
	case "Creation Time":
		kind = KindDates
	case "Software":
		kind = KindSoftware
	case "Comment", "Description", "Title", "Disclaimer", "Warning", "Source":
		kind = KindComment
	default:
		kind = KindUserData
	}
	// The keyword is file text, so it goes into the location only as a value.
	j.removeValue(kind, typ+" text chunk", string(keyword))
}
