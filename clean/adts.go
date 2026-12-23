package clean

import (
	"bytes"
	"fmt"
)

// cleanADTS keeps the ADTS AAC frames and drops what surrounds them: an ID3v2
// tag in front, an ID3v1 block behind, and any bytes between frames. The frames
// are copied byte for byte. Raw AAC without ADTS headers cannot be walked and is
// not accepted.
func cleanADTS(j *job, data []byte) ([]byte, error) {
	start := 0
	if bytes.HasPrefix(data, []byte("ID3")) {
		n, ok := id3v2Size(data)
		if !ok || n > len(data) {
			return nil, fmt.Errorf("%w: bad ID3v2 tag size", ErrMalformed)
		}
		if err := removeID3v2(j, data[:n]); err != nil {
			return nil, err
		}
		start = n
	}
	end := removeTail(j, data, start)
	out := make([]byte, 0, end-start)
	pos := start
	frames := 0
	for pos < end {
		if err := j.tick(); err != nil {
			return nil, err
		}
		n, ok := adtsFrameLen(data[pos:end])
		if !ok {
			next, found := adtsNextFrame(data, pos, end)
			if !found {
				break
			}
			j.remove(KindUnknownBlock, "bytes between ADTS frames", next-pos)
			pos = next
			continue
		}
		out = append(out, data[pos:pos+n]...)
		frames++
		pos += n
	}
	if frames == 0 {
		return nil, fmt.Errorf("%w: no ADTS frames", ErrMalformed)
	}
	if pos < end {
		j.remove(KindTrailing, "after the last ADTS frame", end-pos)
	}
	j.keep(KindStructure, "ADTS AAC frames", frames)
	return out, nil
}

// adtsFrameLen reads the 13-bit frame length from an ADTS header at the start of
// b. ok is false when there is no sync word, the layer bits are not zero, or the
// frame is longer than b.
func adtsFrameLen(b []byte) (int, bool) {
	if len(b) < 7 || b[0] != 0xFF || b[1]&0xF0 != 0xF0 || b[1]&0x06 != 0 {
		return 0, false
	}
	n := int(b[3]&0x03)<<11 | int(b[4])<<3 | int(b[5]>>5)
	if n < 7 || n > len(b) {
		return 0, false
	}
	return n, true
}

// adtsNextFrame finds the next offset after from where an ADTS frame starts and
// is followed by another frame or by the end of the audio.
func adtsNextFrame(data []byte, from, end int) (int, bool) {
	for p := from + 1; p < end-7; p++ {
		n, ok := adtsFrameLen(data[p:end])
		if !ok {
			continue
		}
		q := p + n
		if q == end {
			return p, true
		}
		if _, ok2 := adtsFrameLen(data[q:end]); ok2 {
			return p, true
		}
	}
	return 0, false
}
