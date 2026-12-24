package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// riffChunk is one chunk of a RIFF container: a four-letter type and its data.
type riffChunk struct {
	typ  string
	body []byte
}

// readRIFFChunks splits the payload of a RIFF container into chunks. Each
// chunk's size is checked against the payload. Padding after an odd-sized chunk
// is skipped. It returns the chunks and an error for a size that runs past the
// payload.
func readRIFFChunks(j *job, payload []byte) ([]riffChunk, error) {
	var chunks []riffChunk
	pos := 0
	for pos < len(payload) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if len(payload)-pos < 8 {
			return nil, fmt.Errorf("%w: short RIFF chunk header", ErrMalformed)
		}
		typ := string(payload[pos : pos+4])
		n := int(le32(payload, pos+4))
		if n < 0 || n > len(payload)-pos-8 {
			return nil, fmt.Errorf("%w: RIFF chunk size is wrong", ErrMalformed)
		}
		chunks = append(chunks, riffChunk{typ: typ, body: payload[pos+8 : pos+8+n]})
		pos += 8 + n + n%2
	}
	return chunks, nil
}

// appendRIFFChunk writes one chunk, padded to an even length as RIFF requires.
func appendRIFFChunk(out []byte, typ string, body []byte) []byte {
	out = append(out, typ...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

// cleanWebP rewrites a WebP file. Image data (VP8, VP8L, ALPH, animation frames)
// is copied unchanged. Exif and XMP chunks are removed, and the VP8X flags that
// announce them are set to match what is kept. The colour profile is kept unless
// it is dropped. Unknown chunks are removed. Bytes after the RIFF container are
// dropped.
func cleanWebP(j *job, data []byte) ([]byte, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, fmt.Errorf("%w: missing WEBP header", ErrMalformed)
	}
	riffSize := int(le32(data, 4)) + 8
	if riffSize < 12 || riffSize > len(data) {
		return nil, fmt.Errorf("%w: RIFF size does not match the file", ErrMalformed)
	}
	if riffSize < len(data) {
		j.remove(KindTrailing, "after the RIFF container", len(data)-riffSize)
	}
	chunks, err := readRIFFChunks(j, data[12:riffSize])
	if err != nil {
		return nil, err
	}
	var body, vp8x []byte
	hasVP8X, sawImage, emittedExif, orientDone, iccDone := false, false, false, false, false
	for _, c := range chunks {
		switch c.typ {
		case "VP8X":
			if len(c.body) < 10 {
				return nil, fmt.Errorf("%w: short VP8X chunk", ErrMalformed)
			}
			hasVP8X = true
			vp8x = append([]byte(nil), c.body...)
		case "VP8 ", "VP8L":
			j.keep(KindStructure, "WebP picture data (kept as it is; not searched for hidden bytes)", 1)
			sawImage = true
			body = appendRIFFChunk(body, c.typ, c.body)
		case "ALPH", "ANIM":
			body = appendRIFFChunk(body, c.typ, c.body)
		case "ANMF":
			sawImage = true
			j.keep(KindStructure, "WebP picture data (kept as it is; not searched for hidden bytes)", 1)
			frame, err := cleanANMF(j, c.body)
			if err != nil {
				return nil, err
			}
			body = appendRIFFChunk(body, "ANMF", frame)
		case "ICCP":
			if j.opts.DropColorProfile {
				j.remove(KindColorProfile, "ICCP colour profile (dropped by option)", 1)
				continue
			}
			if iccDone {
				// The format has one profile. More would be scrubbed and written each.
				j.remove(KindColorProfile, "second ICCP colour profile", 1)
				continue
			}
			iccDone = true
			scrubbed, ok := scrubICC(j, c.body)
			if !ok {
				j.remove(KindColorProfile, "ICCP colour profile could not be parsed (dropped)", 1)
				continue
			}
			j.keep(KindColorProfile, "ICCP colour profile (identifying fields scrubbed)", 1)
			body = appendRIFFChunk(body, "ICCP", scrubbed)
		case "EXIF":
			orient, err := tallyExif(j, stripExifPrefix(c.body), "EXIF chunk")
			if err != nil {
				return nil, err
			}
			switch {
			case orientDone:
			case keepOrientation(orient):
				j.keep(KindOrientation, fmt.Sprintf("EXIF orientation %d, rebuilt as the only tag", orient), 1)
				body = appendRIFFChunk(body, "EXIF", exifOrientationOnly(orient))
				emittedExif = true
			case orient != 0:
				j.remove(KindOrientation, "EXIF orientation 1 (normal), not needed", 1)
			}
			orientDone = true
		case "XMP ":
			j.remove(KindXMP, "XMP chunk", 1)
		default:
			j.remove(KindUnknownBlock, "WEBP chunk "+c.typ, 1)
		}
	}
	if !sawImage {
		return nil, fmt.Errorf("%w: WEBP has no image data", ErrMalformed)
	}
	if hasVP8X {
		// The flags say which metadata chunks exist. Only the Exif flag can be
		// set here, and only when an Exif chunk is written.
		vp8x[0] &^= 0x0C
		if emittedExif {
			vp8x[0] |= 0x08
		}
		body = append(appendRIFFChunk(nil, "VP8X", vp8x), body...)
	}
	out := make([]byte, 0, len(body)+12)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+len(body)))
	out = append(out, "WEBP"...)
	return append(out, body...), nil
}

// stripExifPrefix removes the "Exif\0\0" marker some writers put before the
// TIFF data inside an EXIF chunk.
func stripExifPrefix(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte("Exif\x00\x00"))
}

// cleanANMF rewrites one animation frame: its header is kept, and its image
// sub-chunks are kept or removed by the same rules as the file.
func cleanANMF(j *job, payload []byte) ([]byte, error) {
	if len(payload) < 16 {
		return nil, fmt.Errorf("%w: short ANMF frame", ErrMalformed)
	}
	subs, err := readRIFFChunks(j, payload[16:])
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), payload[:16]...)
	for _, s := range subs {
		switch s.typ {
		case "ALPH", "VP8 ", "VP8L":
			out = appendRIFFChunk(out, s.typ, s.body)
		case "ICCP":
			if j.opts.DropColorProfile {
				j.remove(KindColorProfile, "ANMF ICC profile (dropped by option)", 1)
				continue
			}
			scrubbed, ok := scrubICC(j, s.body)
			if !ok {
				j.remove(KindColorProfile, "ANMF ICC profile could not be parsed (dropped)", 1)
				continue
			}
			j.keep(KindColorProfile, "ANMF ICC profile (identifying fields scrubbed)", 1)
			out = appendRIFFChunk(out, s.typ, scrubbed)
		case "EXIF", "XMP ":
			j.remove(KindXMP, "ANMF "+s.typ+" chunk", 1)
		default:
			j.remove(KindUnknownBlock, "ANMF chunk "+s.typ, 1)
		}
	}
	return out, nil
}
