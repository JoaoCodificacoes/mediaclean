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
			start, err := gifImageData(data, pos)
			if err != nil {
				return nil, err
			}
			end, err := gifSubBlocksEnd(data, start)
			if err != nil {
				return nil, err
			}
			out = append(out, data[pos:start]...)
			pixels := int(le16(data, pos+5)) * int(le16(data, pos+7))
			if int64(pixels) > j.opts.MaxPixels {
				// The screen was checked, but decoders also allocate the size of the frame.
				return nil, fmt.Errorf("%w: GIF frame has more than %d pixels", ErrLimit, j.opts.MaxPixels)
			}
			out = gifImageBlocks(j, out, data[start:end], data[start-1], pixels)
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

// gifImageData returns the offset of the data sub-blocks of the image at pos, after
// its descriptor, an optional local colour table and the LZW minimum code size.
func gifImageData(data []byte, pos int) (int, error) {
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
	return p + 1, nil
}

// gifImageBlocks appends the data sub-blocks of an image up to the byte that holds its
// last pixel or end code. A decoder reads no further, so bytes after it are dropped.
func gifImageBlocks(j *job, out, blocks []byte, minCode byte, pixels int) []byte {
	payload := gifPayload(blocks, 0, len(blocks))
	used, ok := gifLZWEnd(payload, int(minCode), pixels)
	if !ok {
		j.keep(KindStructure, "GIF picture data that ends early or is damaged (kept whole, not checked)", 1)
		return append(out, blocks...)
	}
	j.keep(KindStructure, "GIF picture data and colour tables", 1)
	if used == len(payload) {
		return append(out, blocks...)
	}
	j.remove(KindTrailing, "after the end of a GIF picture", len(payload)-used)
	for p := 0; used > 0; {
		n := min(int(blocks[p]), used)
		out = append(out, byte(n))
		out = append(out, blocks[p+1:p+1+n]...)
		p += 1 + n
		used -= n
	}
	return append(out, 0)
}

// gifLZWEnd returns how many bytes of LZW data a decoder reads for an image of the
// given number of pixels. It follows the codes without the pixels: the length of the
// run that each code stands for is enough. ok is false when the data is not valid or
// stops before the image is complete without an end code.
func gifLZWEnd(b []byte, minCode, pixels int) (used int, ok bool) {
	if minCode < 1 || minCode > 11 {
		return 0, false
	}
	clearCode := 1 << minCode
	var runs [4096]int
	for i := range clearCode {
		runs[i] = 1
	}
	next, width, prev, done := clearCode+2, minCode+1, -1, 0
	bits, have, pos := 0, 0, 0
	for {
		for have < width {
			if pos == len(b) {
				// Some encoders leave out the end code.
				return pos, done >= pixels
			}
			bits |= int(b[pos]) << have
			have += 8
			pos++
		}
		code := bits & (1<<width - 1)
		before := pos - have/8
		bits >>= width
		have -= width
		if code == clearCode {
			next, width, prev = clearCode+2, minCode+1, -1
			continue
		}
		if code == clearCode+1 {
			return pos, true
		}
		if done >= pixels {
			return before, true
		}
		if code > next || code == next && (prev < 0 || next == len(runs)) || prev < 0 && code > clearCode {
			return 0, false
		}
		if prev >= 0 && next < len(runs) {
			runs[next] = runs[prev] + 1
			next++
			if next == 1<<width && width < 12 {
				width++
			}
		}
		done += runs[code]
		prev = code
	}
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
	case 0xF9:
		// The decoder reads a 4-byte body (disposal, delay, transparent index).
		// That body is rebuilt as one block; any other bytes are dropped and listed.
		if len(payload) < 4 {
			j.remove(KindUnknownBlock, "short GIF graphic control extension", 1)
			return end, nil
		}
		if len(payload) > 4 {
			j.remove(KindUnknownBlock, "GIF graphic control extension extra bytes", len(payload)-4)
		}
		j.keep(KindStructure, "GIF graphic control extension (frame timing and transparency)", 1)
		*out = append(*out, 0x21, 0xF9, 0x04)
		*out = append(*out, payload[:4]...)
		*out = append(*out, 0x00)
		return end, nil
	case 0xFF:
		if bytes.HasPrefix(payload, []byte("ICCRGBG1012")) {
			// The ICC application extension carries a colour profile, which decides
			// how the colours are shown. The profile is scrubbed like one in a JPEG.
			scrubbed, ok := scrubICC(j, payload[11:])
			if !ok {
				j.remove(KindColorProfile, "GIF ICC profile (unparseable, dropped)", 1)
				return end, nil
			}
			j.keep(KindColorProfile, "GIF ICC profile (scrubbed, colour decides the display)", 1)
			*out = append(*out, gifApplicationBlock("ICCRGBG1012", scrubbed)...)
			return end, nil
		}
		if !gifKnownApp(payload) {
			j.remove(KindUnknownBlock, "GIF application extension", 1)
			return end, nil
		}
		if bytes.HasPrefix(payload, []byte("XMP DataXMP")) {
			j.remove(KindXMP, "GIF XMP application block", 1)
			return end, nil
		}
		// Only the 3-byte loop count is written; the rest of the block is free space.
		if len(payload) < 14 || payload[11] != 1 {
			j.remove(KindUnknownBlock, "GIF application extension without a loop count", 1)
			return end, nil
		}
		if len(payload) > 14 {
			j.remove(KindUnknownBlock, "GIF loop extension extra bytes", len(payload)-14)
		}
		j.keep(KindStructure, "GIF application extension (playback loop or animation)", 1)
		*out = append(*out, gifApplicationBlock(string(payload[:11]), payload[11:14])...)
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

// gifApplicationBlock writes an application extension with the given 8-byte
// identifier and 3-byte authentication code (11 bytes together), followed by
// data split into sub-blocks of at most 255 bytes.
func gifApplicationBlock(ident string, data []byte) []byte {
	out := []byte{0x21, 0xFF, 0x0B}
	out = append(out, ident...)
	for len(data) > 0 {
		n := min(255, len(data))
		out = append(out, byte(n))
		out = append(out, data[:n]...)
		data = data[n:]
	}
	return append(out, 0)
}
