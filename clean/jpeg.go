package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// cleanJPEG rewrites a JPEG segment by segment. Header tables and the entropy
// coded scan are copied byte for byte, so the decoded pixels do not change.
// Metadata segments (Exif, XMP, IPTC, comments, vendor blocks) are dropped. The
// orientation is kept as a rebuilt Exif segment with only that tag. Bytes after
// the end-of-image marker, such as the secondary pictures of an MPO file or the
// video of a motion photo, are dropped and reported.
func cleanJPEG(j *job, data []byte) ([]byte, error) {
	return cleanJPEGMode(j, data, false)
}

// cleanJPEGFrame cleans one Motion JPEG frame of an AVI file. It is cleanJPEG
// except that the AVI1 APP0 segment, which muxers write to say how the frame is
// interleaved, is kept. Huffman tables may be absent, as they often are in AVI
// frames; the decoder uses the standard ones.
func cleanJPEGFrame(j *job, data []byte) ([]byte, error) {
	return cleanJPEGMode(j, data, true)
}

func cleanJPEGMode(j *job, data []byte, aviFrame bool) ([]byte, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, fmt.Errorf("%w: missing JPEG start marker", ErrMalformed)
	}
	st := jpegState{aviFrame: aviFrame}
	out := make([]byte, 0, len(data))
	out = append(out, 0xFF, 0xD8)
	pos := 2
	for {
		if err := j.tick(); err != nil {
			return nil, err
		}
		marker, next, err := readMarker(data, pos)
		if err != nil {
			return nil, err
		}
		pos = next
		if marker == 0xD9 {
			out = append(out, 0xFF, 0xD9)
			if pos < len(data) {
				// An MPO file (multi-picture JPEG) holds a second picture after the
				// first end-of-image. That picture is dropped and reported as its
				// own item, so the report does not describe it as stray bytes.
				if len(data)-pos >= 2 && data[pos] == 0xFF && data[pos+1] == 0xD8 {
					j.remove(KindUnknownBlock, "second picture after the first JPEG image (MPO)", 1)
				} else {
					j.remove(KindTrailing, "after the end of the JPEG image", len(data)-pos)
				}
			}
			break
		}
		if isStandaloneMarker(marker) {
			return nil, fmt.Errorf("%w: unexpected JPEG marker", ErrMalformed)
		}
		if pos+2 > len(data) {
			return nil, fmt.Errorf("%w: truncated JPEG segment", ErrMalformed)
		}
		segLen := int(be16mustOK(data, pos))
		if segLen < 2 || pos+segLen > len(data) {
			return nil, fmt.Errorf("%w: JPEG segment length is wrong", ErrMalformed)
		}
		body := data[pos+2 : pos+segLen]
		segEnd := pos + segLen
		if marker == 0xDA {
			out = appendSegment(out, marker, body)
			scanEnd := jpegScanEnd(data, segEnd)
			j.keep(KindStructure, "JPEG picture data (kept as it is; not searched for hidden bytes)", 1)
			out = append(out, data[segEnd:scanEnd]...)
			st.sawScan = true
			pos = scanEnd
			continue
		}
		var err2 error
		out, err2 = st.handleSegment(j, out, marker, body)
		if err2 != nil {
			return nil, err2
		}
		pos = segEnd
	}
	if !st.sawFrame || !st.sawScan {
		return nil, fmt.Errorf("%w: JPEG has no frame or no scan", ErrMalformed)
	}
	return out, nil
}

// jpegState records what the walk has seen and where the rebuilt orientation
// goes. The orientation block is written once, at the first Exif segment.
type jpegState struct {
	sawFrame bool
	sawScan  bool
	exifDone bool
	aviFrame bool // keep the AVI1 APP0 segment of Motion JPEG frames
}

// handleSegment decides what happens to one non-scan segment and appends the
// bytes it keeps to out.
func (st *jpegState) handleSegment(j *job, out []byte, marker byte, body []byte) ([]byte, error) {
	switch {
	case marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC:
		if len(body) < 5 {
			return nil, fmt.Errorf("%w: short JPEG frame header", ErrMalformed)
		}
		h := int64(be16mustOK(body, 1))
		w := int64(be16mustOK(body, 3))
		if w*h > j.opts.MaxPixels {
			return nil, fmt.Errorf("%w: JPEG has more than %d pixels", ErrLimit, j.opts.MaxPixels)
		}
		st.sawFrame = true
		j.keep(KindStructure, "JPEG frame header (needed to decode)", 1)
		return appendSegment(out, marker, body), nil
	case marker == 0xC4, marker == 0xDB, marker == 0xDD, marker == 0xDC, marker == 0xC8, marker == 0xCC:
		// Huffman, quantisation, restart and arithmetic tables are decoder input.
		// They are kept as they are and listed, so the report matches the output.
		j.keep(KindStructure, fmt.Sprintf("JPEG decoding table or parameter segment 0x%02X (needed to decode)", marker), 1)
		return appendSegment(out, marker, body), nil
	case marker == 0xE0 && st.aviFrame && bytes.HasPrefix(body, []byte("AVI1")):
		return appendSegment(out, marker, body), nil
	case marker == 0xE0:
		return st.appSegmentJFIF(j, out, marker, body), nil
	case marker == 0xE1:
		return st.appSegmentExif(j, out, marker, body)
	case marker == 0xE2:
		return st.appSegmentICC(j, out, marker, body), nil
	case marker == 0xEE:
		if bytes.HasPrefix(body, []byte("Adobe")) {
			j.keep(KindStructure, "APP14 Adobe colour transform flag (needed to decode)", 1)
			return appendSegment(out, marker, body), nil
		}
		j.remove(KindUnknownBlock, "APP14 (not Adobe)", 1)
		return out, nil
	case marker == 0xFE:
		j.removeValue(KindComment, "COM", string(body))
		return out, nil
	case marker == 0xED:
		j.remove(KindIPTC, "APP13 Photoshop resources (IPTC and others)", 1)
		return out, nil
	case marker >= 0xE3 && marker <= 0xEF:
		j.remove(KindUnknownBlock, fmt.Sprintf("APP%d", marker-0xE0), 1)
		return out, nil
	}
	// Any other marker is not one the decoder needs (the ones it needs are
	// matched above), so its segment is dropped and listed. Keeping it would copy
	// bytes the walk never identified, which can carry text.
	j.remove(KindUnknownBlock, fmt.Sprintf("JPEG segment 0x%02X", marker), 1)
	return out, nil
}

// jfifFields is the length of the name, version and density of a JFIF header. The two sides
// of a thumbnail (one byte each) and the thumbnail follow.
const jfifFields = 12

// appSegmentJFIF keeps the JFIF header and drops the JFIF extension, which can
// carry a thumbnail, and any other APP0 variant.
func (st *jpegState) appSegmentJFIF(j *job, out []byte, marker byte, body []byte) []byte {
	switch {
	case bytes.HasPrefix(body, []byte("JFIF\x00")):
		j.keep(KindStructure, "APP0 JFIF header (density and version)", 1)
		if len(body) > jfifFields+2 {
			j.remove(KindThumbnail, "APP0 JFIF thumbnail or bytes after the header", 1)
			body = append(bytes.Clone(body[:jfifFields]), 0, 0)
		}
		return appendSegment(out, marker, body)
	case bytes.HasPrefix(body, []byte("JFXX\x00")):
		j.remove(KindThumbnail, "APP0 JFXX extension", 1)
		return out
	}
	j.remove(KindUnknownBlock, "APP0 (not JFIF)", 1)
	return out
}

// appSegmentExif handles APP1. An Exif block is listed item by item and replaced
// by a rebuilt orientation block when the orientation changes the picture. XMP
// blocks are removed.
func (st *jpegState) appSegmentExif(j *job, out []byte, marker byte, body []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(body, []byte("Exif\x00\x00")):
		orient, err := tallyExif(j, body[6:], "APP1 Exif")
		if err != nil {
			return nil, err
		}
		if j.pdfImage {
			if orient != 0 {
				j.remove(KindOrientation, "APP1 orientation ignored by PDF viewers, removed", 1)
			}
			return out, nil
		}
		if st.exifDone {
			return out, nil
		}
		st.exifDone = true
		if keepOrientation(orient) {
			j.keep(KindOrientation, fmt.Sprintf("APP1 orientation %d, rebuilt as the only tag", orient), 1)
			return appendSegment(out, marker, append([]byte("Exif\x00\x00"), exifOrientationOnly(orient)...)), nil
		}
		if orient != 0 {
			j.remove(KindOrientation, "APP1 orientation 1 (normal), not needed", 1)
		}
		return out, nil
	case bytes.HasPrefix(body, []byte("http://ns.adobe.com/xap/1.0/\x00")):
		j.remove(KindXMP, "APP1 XMP packet", 1)
		return out, nil
	case bytes.HasPrefix(body, []byte("http://ns.adobe.com/xmp/extension/\x00")):
		j.remove(KindXMP, "APP1 extended XMP", 1)
		return out, nil
	}
	j.remove(KindUnknownBlock, "APP1 (not Exif or XMP)", 1)
	return out, nil
}

// appSegmentICC keeps the colour profile unless the caller drops it. It removes
// the multi-picture index (MPF) and FlashPix blocks.
func (st *jpegState) appSegmentICC(j *job, out []byte, marker byte, body []byte) []byte {
	switch {
	case bytes.HasPrefix(body, []byte("ICC_PROFILE\x00")):
		if j.opts.DropColorProfile {
			j.remove(KindColorProfile, "APP2 ICC profile (dropped by option)", 1)
			return out
		}
		// The header is "ICC_PROFILE\0", the segment number and the segment count.
		// A profile split over segments is not scrubbed, so it is dropped.
		if len(body) < 14 || body[12] != 1 || body[13] != 1 {
			j.remove(KindColorProfile, "APP2 ICC profile split over several segments (dropped)", 1)
			return out
		}
		scrubbed, ok := scrubICC(j, body[14:])
		if !ok || len(scrubbed)+14+2 > 0xFFFF {
			j.remove(KindColorProfile, "APP2 ICC profile could not be parsed (dropped)", 1)
			return out
		}
		j.keep(KindColorProfile, "APP2 ICC profile (identifying fields scrubbed)", 1)
		return appendSegment(out, marker, append(append([]byte(nil), body[:14]...), scrubbed...))
	case bytes.HasPrefix(body, []byte("MPF\x00")):
		j.remove(KindStructure, "APP2 MPF index (multi-picture)", 1)
		return out
	}
	j.remove(KindUnknownBlock, "APP2 (not ICC or MPF)", 1)
	return out
}

// jpegScanEnd returns the offset where the entropy-coded scan that starts at
// start ends: the next marker that is not a stuffed zero byte, a restart marker
// or a fill byte.
//
//go:noinline
func jpegScanEnd(data []byte, start int) int {
	i := start
	for i < len(data) {
		i = nextScanCandidate(data, i)
		if i+1 >= len(data) {
			return len(data)
		}
		n := data[i+1]
		switch {
		case n == 0x00, n >= 0xD0 && n <= 0xD7:
			i += 2
		case n == 0xFF:
			i++
		default:
			return i
		}
	}
	return len(data)
}

// nextFF returns the index of the first 0xFF byte at or after i, or len(data)
// if there is none. It reads eight bytes at a time and only looks byte by byte
// inside a word that holds a 0xFF: most of an entropy-coded scan has none, and
// one 64-bit load is much cheaper than eight byte loads in the WebAssembly build.
//
//go:noinline
func nextFF(data []byte, i int) int {
	n := len(data)
	for i+8 <= n {
		x := binary.LittleEndian.Uint64(data[i:]) ^ ^uint64(0)
		// Exact test for a zero byte in x, which is a 0xFF byte in data.
		if (x-0x0101010101010101)&^x&0x8080808080808080 != 0 {
			break
		}
		i += 8
	}
	for i < n && data[i] != 0xFF {
		i++
	}
	return i
}

// readMarker reads the marker at pos, skipping fill bytes (0xFF). It returns the
// marker code and the offset just after it.
func readMarker(data []byte, pos int) (byte, int, error) {
	if pos >= len(data) || data[pos] != 0xFF {
		return 0, 0, fmt.Errorf("%w: expected a JPEG marker", ErrMalformed)
	}
	i := pos + 1
	for i < len(data) && data[i] == 0xFF {
		i++
	}
	if i >= len(data) {
		return 0, 0, fmt.Errorf("%w: JPEG ends inside a marker", ErrMalformed)
	}
	return data[i], i + 1, nil
}

// isStandaloneMarker reports markers that have no length field and are not
// valid between segments.
func isStandaloneMarker(m byte) bool {
	return m == 0x00 || m == 0x01 || (m >= 0xD0 && m <= 0xD7)
}

// appendSegment writes marker and body as one segment with its length field.
func appendSegment(out []byte, marker byte, body []byte) []byte {
	n := len(body) + 2
	out = append(out, 0xFF, marker, byte(n>>8), byte(n))
	return append(out, body...)
}

// be16mustOK reads a big-endian uint16 that the caller has already checked is
// in range. A missing value reads as zero, which the callers then reject.
func be16mustOK(b []byte, off int) uint16 {
	v, _ := be16(b, off)
	return v
}
