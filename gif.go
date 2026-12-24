package mediaclean

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/gif"
	"time"
)

// GIF block introducers and labels.
const (
	gifExtIntro   = 0x21
	gifImageIntro = 0x2C
	gifTrailer    = 0x3B
	gifLabelGCE   = 0xF9
)

// processGIF walks the blocks and checks the frame count, screen size, pixel
// total and delay before gif.DecodeAll allocates anything. It then decodes and
// re-encodes, which keeps the loop count, disposal and delays but drops
// comments, other application extensions and trailing data.
func processGIF(ctx context.Context, l Limits, data []byte) (Result, error) {
	st, err := walkGIF(l, data)
	if err != nil {
		return Result{}, err
	}
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	g, decodeErr := gif.DecodeAll(ctxReader{ctx, bytes.NewReader(data)})
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	if decodeErr != nil {
		return Result{}, refuse(ReasonBadType)
	}
	out, err := encodeGIF(g, int(l.GIFStoredBytes))
	if err != nil {
		return Result{}, err
	}
	return Result{
		Data:        out,
		ContentType: "image/gif",
		Width:       int32(st.width),
		Height:      int32(st.height),
		DurationMs:  int32(st.delayCS * 10),
	}, nil
}

// gifStats is what the walk learned about a file that passed its caps.
type gifStats struct {
	width, height int
	frames        int
	area          int64 // screen pixels summed over frames
	delayCS       int
}

// walkGIF reads every block header and checks the caps. It reads each sub-block
// length and bounds it against the file, so a truncated or lying file is
// refused as bad_type instead of read past its end.
func walkGIF(l Limits, data []byte) (gifStats, error) {
	if len(data) < 13 {
		return gifStats{}, refuse(ReasonBadType)
	}
	st := gifStats{
		width:  int(binary.LittleEndian.Uint16(data[6:8])),
		height: int(binary.LittleEndian.Uint16(data[8:10])),
	}
	if st.width == 0 || st.height == 0 {
		return gifStats{}, refuse(ReasonBadType)
	}
	if st.width > l.GIFScreen || st.height > l.GIFScreen {
		return gifStats{}, refuse(ReasonTooManyPixels)
	}
	pos, err := skipColorTable(data, 13, data[10])
	if err != nil {
		return gifStats{}, err
	}
	return walkBlocks(l, data, pos, st)
}

// walkBlocks visits blocks from pos to the trailer, updating st.
func walkBlocks(l Limits, data []byte, pos int, st gifStats) (gifStats, error) {
	pendingDelay := 0
	for {
		if pos >= len(data) {
			return gifStats{}, refuse(ReasonBadType) // no trailer
		}
		switch data[pos] {
		case gifTrailer:
			if st.frames == 0 {
				return gifStats{}, refuse(ReasonBadType)
			}
			return st, nil
		case gifExtIntro:
			d, isGCE, next, err := readExtension(data, pos)
			if err != nil {
				return gifStats{}, err
			}
			if isGCE {
				pendingDelay = d
			}
			pos = next
		case gifImageIntro:
			next, err := checkFrame(l, data, pos, &st, pendingDelay)
			if err != nil {
				return gifStats{}, err
			}
			pendingDelay = 0
			pos = next
		default:
			return gifStats{}, refuse(ReasonBadType)
		}
	}
}

// readExtension returns the delay of a graphic control extension, whether the
// extension is one, and the position after it. The delay applies to the next
// frame, so other extensions in between must not clear it.
func readExtension(data []byte, pos int) (int, bool, int, error) {
	if pos+2 > len(data) {
		return 0, false, 0, refuse(ReasonBadType)
	}
	label := data[pos+1]
	first, next, err := readSubBlocks(data, pos+2)
	if err != nil {
		return 0, false, 0, err
	}
	if label == gifLabelGCE && len(first) >= 4 {
		return int(binary.LittleEndian.Uint16(first[1:3])), true, next, nil
	}
	return 0, label == gifLabelGCE, next, nil
}

// checkFrame validates one image descriptor and its data, and adds it to st.
func checkFrame(l Limits, data []byte, pos int, st *gifStats, delay int) (int, error) {
	if pos+10 > len(data) {
		return 0, refuse(ReasonBadType)
	}
	left := int(binary.LittleEndian.Uint16(data[pos+1 : pos+3]))
	top := int(binary.LittleEndian.Uint16(data[pos+3 : pos+5]))
	fw := int(binary.LittleEndian.Uint16(data[pos+5 : pos+7]))
	fh := int(binary.LittleEndian.Uint16(data[pos+7 : pos+9]))
	if fw == 0 || fh == 0 || left+fw > st.width || top+fh > st.height {
		return 0, refuse(ReasonBadType)
	}
	st.frames++
	if st.frames > l.GIFFrames {
		return 0, refuse(ReasonTooManyFrames)
	}
	st.area += int64(st.width) * int64(st.height)
	if st.area > l.GIFArea {
		return 0, refuse(ReasonTooManyPixels)
	}
	st.delayCS += delay
	// GIF delays are in centiseconds, so the cap is converted once per frame.
	if st.delayCS > int(l.GIFDelay/(10*time.Millisecond)) {
		return 0, refuse(ReasonTooLong)
	}
	return skipFrameData(data, pos+9)
}

// skipFrameData moves past a frame's optional local colour table, its LZW
// minimum code size and its image sub-blocks. pos is the packed-fields byte
// of the image descriptor.
func skipFrameData(data []byte, pos int) (int, error) {
	pos, err := skipColorTable(data, pos+1, data[pos])
	if err != nil {
		return 0, err
	}
	if pos >= len(data) { // LZW minimum code size
		return 0, refuse(ReasonBadType)
	}
	_, next, err := readSubBlocks(data, pos+1)
	return next, err
}

// skipColorTable returns the position after a colour table, if packed says
// there is one (high bit set; table size is in the low three bits).
func skipColorTable(data []byte, pos int, packed byte) (int, error) {
	if packed&0x80 == 0 {
		return pos, nil
	}
	size := 3 * (1 << (int(packed&0x07) + 1))
	if pos+size > len(data) {
		return 0, refuse(ReasonBadType)
	}
	return pos + size, nil
}

// readSubBlocks reads a run of length-prefixed sub-blocks ending in a zero
// length. It returns the first block's bytes (for the GCE) and the position after.
func readSubBlocks(data []byte, pos int) ([]byte, int, error) {
	var first []byte
	for {
		if pos >= len(data) {
			return nil, 0, refuse(ReasonBadType)
		}
		n := int(data[pos])
		pos++
		if n == 0 {
			return first, pos, nil
		}
		if pos+n > len(data) {
			return nil, 0, refuse(ReasonBadType)
		}
		if first == nil {
			first = data[pos : pos+n]
		}
		pos += n
	}
}

// encodeGIF re-encodes g and refuses output above maxBytes. The cap is a
// parameter so tests can exercise the refusal with a small value.
func encodeGIF(g *gif.GIF, maxBytes int) ([]byte, error) {
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		return nil, refuse(ReasonBadType)
	}
	if buf.Len() > maxBytes {
		return nil, refuse(ReasonTooLarge)
	}
	return buf.Bytes(), nil
}
