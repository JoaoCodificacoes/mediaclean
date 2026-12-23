package clean

import (
	"bytes"
	"fmt"
)

// MPEG audio layer III frame tables (ISO 11172-3 and 13818-3). Index 0 is "free
// format", which cannot be walked, so such files are refused.
var (
	mp3BitrateV1L3 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitrateV2L3 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	// Sample rates by the two version bits: 0 = MPEG-2.5, 2 = MPEG-2, 3 = MPEG-1.
	mp3SampleRate = [4][4]int{
		{11025, 12000, 8000, 0},
		{0, 0, 0, 0},
		{22050, 24000, 16000, 0},
		{44100, 48000, 32000, 0},
	}
)

// cleanMP3 keeps the MPEG audio frames, byte for byte, and drops everything
// else: the ID3v2 tag in front, ID3v1, APEv2 and Lyrics3 blocks behind, and any
// bytes between frames. The Xing/Info header frame is kept; its encoder string
// is listed as kept.
func cleanMP3(j *job, data []byte) ([]byte, error) {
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
	frames, last := 0, 0
	for pos < end {
		if err := j.tick(); err != nil {
			return nil, err
		}
		n, ok := mp3FrameLen(data[pos:end])
		if !ok {
			next, found := mp3NextFrame(data, pos, end)
			if !found {
				break
			}
			j.remove(KindUnknownBlock, "bytes between MPEG audio frames", next-pos)
			pos = next
			continue
		}
		if frames == 0 && mp3HasInfoTag(data[pos:pos+n]) {
			// The Xing/Info header holds the encoder name in its LAME tag. The
			// name is kept: the tag's CRC is needed to change it, and that
			// algorithm is not verified against a LAME-written tag.
			j.keep(KindEncoder, "Xing/Info header with encoder name (kept; LAME tag CRC not verified)", 1)
		}
		if mp3HasEncoderName(data[pos : pos+n]) {
			j.keep(KindEncoder, "MPEG audio frame data holds an encoder name (kept; frame data is not parsed)", 1)
		}
		last = len(out)
		out = append(out, data[pos:pos+n]...)
		frames++
		pos += n
	}
	if endsWithTag(out) {
		// Without the bytes that followed it, the last frame reads as a tag, and a
		// player would show its text.
		j.remove(KindTags, "last MPEG audio frame, which reads as a tag", 1)
		out = out[:last]
		frames--
	}
	if frames == 0 || endsWithTag(out) {
		return nil, fmt.Errorf("%w: no MPEG audio frames", ErrMalformed)
	}
	if pos < end {
		j.remove(KindTrailing, "after the last MPEG audio frame", end-pos)
	}
	j.keep(KindStructure, "MPEG audio frames (layer III)", frames)
	return out, nil
}

// endsWithTag reports whether a reader would find a tag at the end of the audio, in
// one of the places removeTail looks.
func endsWithTag(b []byte) bool {
	n := len(b)
	return n >= 128 && string(b[n-128:n-125]) == "TAG" ||
		n >= 32 && string(b[n-32:n-24]) == "APETAGEX" ||
		n >= 15 && string(b[n-9:]) == "LYRICS200"
}

// mp3FrameLen reads the header at the start of b and returns the frame length.
// It accepts only layer III frames with a fixed bitrate and a valid sample rate.
// ok is false when b does not start with such a header or the frame is longer
// than b.
func mp3FrameLen(b []byte) (int, bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return 0, false
	}
	version := (b[1] >> 3) & 3 // 3 = MPEG-1, 2 = MPEG-2, 0 = MPEG-2.5
	layer := (b[1] >> 1) & 3
	if version == 1 || layer != 1 {
		return 0, false // reserved version, or not layer III
	}
	// MPEG-2 and MPEG-2.5 share the layer III bitrate table and frame formula.
	bri := int(b[2] >> 4)
	sri := int(b[2]>>2) & 3
	pad := int(b[2]>>1) & 1
	if bri == 0 || bri == 15 || sri == 3 {
		return 0, false
	}
	var bitrate, n int
	rate := mp3SampleRate[version][sri]
	if version == 3 {
		bitrate = mp3BitrateV1L3[bri]
		n = 144*bitrate*1000/rate + pad
	} else {
		bitrate = mp3BitrateV2L3[bri]
		n = 72*bitrate*1000/rate + pad
	}
	if bitrate == 0 || rate == 0 || n < 4 || n > len(b) {
		return 0, false
	}
	return n, true
}

// mp3NextFrame finds the next offset in [from+1, end) where a frame header is
// followed by a second valid header at the end of its frame, or by the end of
// the audio. The second check stops a random 0xFF byte from being taken for a
// frame.
func mp3NextFrame(data []byte, from, end int) (int, bool) {
	for p := from + 1; p < end-3; p++ {
		n, ok := mp3FrameLen(data[p:end])
		if !ok {
			continue
		}
		q := p + n
		if q == end {
			return p, true
		}
		if _, ok2 := mp3FrameLen(data[q:end]); ok2 {
			return p, true
		}
	}
	return 0, false
}

// mp3HasEncoderName reports whether a frame holds an encoder name that LAME or
// FFmpeg writes. Frames are kept byte for byte, so such names are listed as Kept.
func mp3HasEncoderName(frame []byte) bool {
	for _, name := range []string{"LAME", "Lavc", "Lavf"} {
		if bytes.Contains(frame, []byte(name)) {
			return true
		}
	}
	return false
}

// mp3HasInfoTag reports whether a frame carries the Xing or Info header.
func mp3HasInfoTag(frame []byte) bool {
	return bytes.Contains(frame, []byte("Xing")) || bytes.Contains(frame, []byte("Info"))
}
