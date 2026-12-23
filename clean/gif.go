package clean

import (
	"bytes"
	"fmt"
)

// cleanGIF copies the logical screen, colour tables, frames and their LZW data
// unchanged, so every frame decodes to the same pixels. Comment extensions and
// XMP application blocks are removed. Plain-text extensions are kept unless
// RemoveHiddenContent is set, because they are drawn on the image. Bytes after
// the trailer are dropped.
func cleanGIF(j *job, data []byte) ([]byte, error) {
	if len(data) < 13 {
		return nil, fmt.Errorf("%w: GIF header is too short", ErrMalformed)
	}
	if int64(le16(data, 6))*int64(le16(data, 8)) > j.opts.MaxPixels {
		return nil, fmt.Errorf("%w: GIF screen has more than %d pixels", ErrLimit, j.opts.MaxPixels)
	}
	out := make([]byte, 0, len(data))
	pos := 13
	packed := data[10]
	out = append(out, data[:13]...)
	if packed&0x80 != 0 {
		n, ok := gifTableSize(packed)
		if !ok || pos+n > len(data) {
			return nil, fmt.Errorf("%w: GIF global colour table runs past the file", ErrMalformed)
		}
		out = append(out, data[pos:pos+n]...)
		pos += n
	}
	frames := 0
	for {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos >= len(data) {
			return nil, fmt.Errorf("%w: GIF has no trailer", ErrMalformed)
		}
		switch data[pos] {
		case 0x3B:
			out = append(out, 0x3B)
			if pos+1 < len(data) {
				j.remove(KindTrailing, "after the GIF trailer", len(data)-pos-1)
			}
			if frames == 0 {
				return nil, fmt.Errorf("%w: GIF has no image", ErrMalformed)
			}
			return out, nil
		case 0x2C:
			end, err := gifImageEnd(data, pos)
			if err != nil {
				return nil, err
			}
			out = append(out, data[pos:end]...)
			frames++
			pos = end
		case 0x21:
			next, err := gifExtension(j, data, pos, &out)
			if err != nil {
				return nil, err
			}
			pos = next
		default:
			return nil, fmt.Errorf("%w: unknown GIF block", ErrMalformed)
		}
	}
}

// gifTableSize returns the byte size of a colour table from the packed field
// (3 * 2^(n+1)).
func gifTableSize(packed byte) (int, bool) {
	n := int(packed & 0x07)
	return 3 * (1 << (n + 1)), true
}

// gifImageEnd returns the offset just after the image at pos: its descriptor,
// an optional local colour table, the LZW minimum code size and the data
// sub-blocks up to the zero-length terminator.
func gifImageEnd(data []byte, pos int) (int, error) {
	if pos+10 > len(data) {
		return 0, fmt.Errorf("%w: truncated GIF image descriptor", ErrMalformed)
	}
	packed := data[pos+9]
	p := pos + 10
	if packed&0x80 != 0 {
		n, _ := gifTableSize(packed)
		if p+n > len(data) {
			return 0, fmt.Errorf("%w: GIF local colour table runs past the file", ErrMalformed)
		}
		p += n
	}
	if p >= len(data) {
		return 0, fmt.Errorf("%w: truncated GIF image data", ErrMalformed)
	}
	p++ // LZW minimum code size
	return gifSubBlocksEnd(data, p)
}

// gifSubBlocksEnd walks length-prefixed sub-blocks from p and returns the offset
// after the zero-length terminator.
func gifSubBlocksEnd(data []byte, p int) (int, error) {
	for {
		if p >= len(data) {
			return 0, fmt.Errorf("%w: GIF sub-blocks run past the file", ErrMalformed)
		}
		n := int(data[p])
		p++
		if n == 0 {
			return p, nil
		}
		if p+n > len(data) {
			return 0, fmt.Errorf("%w: GIF sub-block runs past the file", ErrMalformed)
		}
		p += n
	}
}

// gifExtension handles the extension at pos. It appends the kept bytes to out
// and returns the offset after the extension.
func gifExtension(j *job, data []byte, pos int, out *[]byte) (int, error) {
	if pos+2 > len(data) {
		return 0, fmt.Errorf("%w: truncated GIF extension", ErrMalformed)
	}
	label := data[pos+1]
	end, err := gifSubBlocksEnd(data, pos+2)
	if err != nil {
		return 0, err
	}
	// The sub-blocks of an extension hold its payload; the first one of an
	// application extension is the 11-byte application identifier.
	payload := gifPayload(data, pos+2, end)
	switch label {
	case 0xF9, 0xFF:
		if label == 0xFF && !gifKnownApp(payload) {
			j.remove(KindUnknownBlock, "GIF application extension", 1)
			return end, nil
		}
		if label == 0xFF && bytes.HasPrefix(payload, []byte("XMP DataXMP")) {
			j.remove(KindXMP, "GIF XMP application block", 1)
			return end, nil
		}
		if label == 0xFF {
			j.keep(KindStructure, "GIF application extension (playback loop or animation)", 1)
		}
		*out = append(*out, data[pos:end]...)
	case 0xFE:
		j.removeValue(KindComment, "GIF comment extension", string(payload))
	case 0x01:
		if j.opts.RemoveHiddenContent {
			j.remove(KindHidden, "GIF plain-text extension", 1)
		} else {
			j.keep(KindHidden, "GIF plain-text extension (drawn on the image; RemoveHiddenContent drops it)", 1)
			*out = append(*out, data[pos:end]...)
		}
	default:
		j.remove(KindUnknownBlock, fmt.Sprintf("GIF extension 0x%02X", label), 1)
	}
	return end, nil
}

// gifPayload returns the bytes of the sub-blocks between p and end, without
// their length bytes, joined in order.
func gifPayload(data []byte, p, end int) []byte {
	var b []byte
	for p < end-1 {
		n := int(data[p])
		if p+1+n > end-1 {
			break
		}
		b = append(b, data[p+1:p+1+n]...)
		p += 1 + n
	}
	return b
}

// gifKnownApp reports the application identifiers kept in the output: the
// Netscape loop extension and the animation extension used by some encoders.
func gifKnownApp(payload []byte) bool {
	return bytes.HasPrefix(payload, []byte("NETSCAPE2.0")) ||
		bytes.HasPrefix(payload, []byte("ANIMEXTS1.0")) ||
		bytes.HasPrefix(payload, []byte("XMP DataXMP"))
}
