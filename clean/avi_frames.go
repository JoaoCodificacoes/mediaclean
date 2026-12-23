package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// AVI stream data. Frames are cleaned by their codec: Motion JPEG frames through
// the JPEG cleaner, MPEG-4 frames without user data, H.264 and HEVC frames with
// their SEI units neutralised by the rules the ISO and Matroska cleaners use.
// Cleaning can change a frame's size; the writer records the new sizes so the
// idx1 and ix entries can be rewritten to match.

// aviTransformFrame returns the cleaned payload of one stream data chunk.
func (w *aviWriter) aviTransformFrame(id string, st aviStream, payload []byte) ([]byte, error) {
	out := append([]byte(nil), payload...)
	if id[2:] == "pc" {
		return out, nil // palette change: no metadata
	}
	switch st.typ {
	case "vids":
		codec := upperASCII(st.codec)
		switch {
		case aviIsJPEG(codec):
			return cleanJPEGFrame(w.j, out)
		case aviIsMPEG4(codec):
			return mpeg4StripUserData(w.j, out), nil
		case aviIsH264(codec):
			return out, annexBNeutralise(w.j, out, codecH264)
		case aviIsHEVC(codec):
			return out, annexBNeutralise(w.j, out, codecH265)
		}
		w.note(fmt.Sprintf("video frames of codec %q copied without inspection", codec), 1)
		return out, nil
	case "auds":
		if bytes.HasPrefix(out, []byte("ID3")) {
			return nil, fmt.Errorf("%w: ID3 tag in an AVI audio frame is not handled", ErrUnsupported)
		}
		if !aviKnownAudioTag(st.tag) {
			w.note(fmt.Sprintf("audio frames of format tag 0x%04X copied without inspection", st.tag), 1)
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: AVI data chunk %q of a %q stream", ErrUnsupported, id, st.typ)
}

// note tallies a finding that is reported once per file, at finish.
func (w *aviWriter) note(text string, n int) {
	if w.notes == nil {
		w.notes = map[string]int{}
	}
	w.notes[text] += n
}

// flushNotes reports the tallied findings in a fixed order.
func (w *aviWriter) flushNotes() {
	for _, k := range w.noteOrder() {
		w.j.keep(KindStructure, k, w.notes[k])
	}
}

func (w *aviWriter) noteOrder() []string {
	var keys []string
	for k := range w.notes {
		keys = append(keys, k)
	}
	// Sorted so that the report does not depend on map iteration order.
	for i := 1; i < len(keys); i++ {
		for k := i; k > 0 && keys[k] < keys[k-1]; k-- {
			keys[k], keys[k-1] = keys[k-1], keys[k]
		}
	}
	return keys
}

// aviKnownAudioTag reports whether the cleaner knows what an audio format tag
// holds. Unknown formats are copied and listed.
func aviKnownAudioTag(tag uint16) bool {
	switch tag {
	case 0x0001, 0x0050, 0x0055, 0x00FF, 0x0161, 0x0162, 0x0163, 0x2000:
		return true
	}
	return false
}

// aviIsJPEG reports whether a video codec is Motion JPEG.
func aviIsJPEG(c string) bool {
	switch c {
	case "MJPG", "MJPEG", "AVDJ":
		return true
	}
	return len(c) == 4 && c[:3] == "AVR"
}

// mpeg4StripUserData removes user data (start code 00 00 01 B2 up to the next
// start code) from an MPEG-4 Part 2 payload. The decoder ignores user data, so
// the decoded pictures do not change; the length of the payload does.
func mpeg4StripUserData(j *job, p []byte) []byte {
	out := make([]byte, 0, len(p))
	i := 0
	for {
		k := aviStartCode(p, i)
		if k < 0 {
			return append(out, p[i:]...)
		}
		if k+3 < len(p) && p[k+3] == 0xB2 {
			out = append(out, p[i:k]...)
			end := aviStartCode(p, k+4)
			if end < 0 {
				end = len(p)
			}
			if aviIsEncoderString(bytes.TrimRight(p[k+4:end], "\x00")) {
				// Removing this string changes the pictures some decoders output
				// (checked with ffmpeg on the gate samples), so it is kept.
				j.keep(KindSoftware, "encoder name in MPEG-4 user data, kept because decoders need it", 1)
				out = append(out, p[k:end]...)
			} else {
				j.remove(KindUserData, "MPEG-4 user data in a video frame", 1)
			}
			i = end
			continue
		}
		out = append(out, p[i:k+3]...)
		i = k + 3
	}
}

// aviIsEncoderString reports whether user data is exactly one of the encoder
// names that change how decoders handle packed B-frames or known encoder bugs:
// DivX<n>b<n>p?, XviD<4 digits>, Lavc<digits and dots>.
func aviIsEncoderString(u []byte) bool {
	switch {
	case bytes.HasPrefix(u, []byte("DivX")):
		return divxString(u[4:])
	case bytes.HasPrefix(u, []byte("XviD")):
		r := u[4:]
		return len(r) == 4 && allDigits(r)
	case bytes.HasPrefix(u, []byte("Lavc")):
		r := u[4:]
		if len(r) == 0 {
			return false
		}
		for _, c := range r {
			if !(c >= '0' && c <= '9') && c != '.' {
				return false
			}
		}
		return true
	}
	return false
}

// divxString matches <digits>[bB]<digits>p? after "DivX".
func divxString(r []byte) bool {
	n := digitsPrefix(r)
	if n == 0 || n >= len(r) {
		return false
	}
	r = r[n:]
	if r[0] != 'b' && r[0] != 'B' {
		return false
	}
	r = r[1:]
	n = digitsPrefix(r)
	if n == 0 {
		return false
	}
	r = r[n:]
	return len(r) == 0 || (len(r) == 1 && r[0] == 'p')
}

func digitsPrefix(r []byte) int {
	n := 0
	for n < len(r) && r[n] >= '0' && r[n] <= '9' {
		n++
	}
	return n
}

func allDigits(r []byte) bool {
	return digitsPrefix(r) == len(r)
}

// aviStartCode returns the position of the next 00 00 01 at or after from, or -1.
func aviStartCode(p []byte, from int) int {
	for i := from; i+2 < len(p); i++ {
		if p[i] == 0 && p[i+1] == 0 && p[i+2] == 1 {
			return i
		}
	}
	return -1
}

// annexBNeutralise neutralises the SEI units of an Annex B frame, with the same
// rule the ISO and Matroska cleaners use (neutraliseSEI). Each NAL unit keeps its
// length, so the frame size does not change.
func annexBNeutralise(j *job, p []byte, c nalCodec) error {
	var starts []int
	for k := aviStartCode(p, 0); k >= 0; k = aviStartCode(p, k+3) {
		starts = append(starts, k+3)
	}
	for n, s := range starts {
		end := len(p)
		if n+1 < len(starts) {
			end = starts[n+1] - 3
		}
		for end > s && p[end-1] == 0 {
			end-- // trailing zero bytes belong to the next start code
		}
		if s >= end {
			continue
		}
		nal := p[s:end]
		if nalIsSEI(c, nal) {
			if err := reportSEI(j, c, nal); err != nil {
				return err
			}
		}
	}
	return nil
}

// aviIgnoresExtradata reports whether decoders ignore the bytes after a video
// stream's BITMAPINFOHEADER and palette for this codec.
func aviIgnoresExtradata(c string) bool {
	switch c {
	case "", "\x00\x00\x00\x00", "MJPG", "MJPEG", "AVDJ", "I420", "IYUV", "YV12", "YUY2", "UYVY", "YUYV", "RGB ":
		return true
	}
	return aviIsJPEG(c)
}

// aviStrh writes the stream header trimmed to the 56-byte structure, with the
// language code cleared (a locale is reported). A 48-byte header is kept as is.
func (w *aviWriter) aviStrh(c aviChunk) error {
	p := w.d[c.pos+8 : c.pos+8+c.size]
	if len(p) < 48 {
		return fmt.Errorf("%w: AVI stream header is too short", ErrMalformed)
	}
	if len(p) > 56 {
		w.j.remove(KindUnknownBlock, "bytes after the AVI stream header", len(p)-56)
	}
	hdr := append([]byte(nil), p[:min(len(p), 56)]...)
	if binary.LittleEndian.Uint16(hdr[14:16]) != 0 {
		binary.LittleEndian.PutUint16(hdr[14:16], 0)
		w.j.remove(KindUnknownBlock, "stream language code (strh wLanguage)", 1)
	}
	w.putHeader(c, hdr)
	return nil
}

// aviStrf writes the stream format trimmed to the structure it declares: the
// BITMAPINFOHEADER and palette for video, the WAVEFORMATEX for audio. Bytes after
// that are codec extradata. Video extradata is kept only where it is user data
// the MPEG-4 rule covers, or where decoders ignore it; otherwise the file is
// refused. Audio extradata beyond the declared size is dropped with a finding.
func (w *aviWriter) aviStrf(c aviChunk) error {
	p := w.d[c.pos+8 : c.pos+8+c.size]
	st := w.cur
	var declared int
	switch st.typ {
	case "vids":
		if len(p) < 40 {
			return fmt.Errorf("%w: AVI video format is too short", ErrMalformed)
		}
		biSize := int(binary.LittleEndian.Uint32(p[0:4]))
		if biSize < 40 || biSize > len(p) {
			return fmt.Errorf("%w: AVI BITMAPINFOHEADER size is wrong", ErrMalformed)
		}
		bits := int(binary.LittleEndian.Uint16(p[14:16]))
		clr := int(binary.LittleEndian.Uint32(p[32:36]))
		pal := clr * 4
		if clr == 0 && bits >= 1 && bits <= 8 {
			pal = (1 << bits) * 4
		}
		declared = biSize + pal
		if declared > len(p) {
			return fmt.Errorf("%w: AVI palette runs past the format", ErrMalformed)
		}
	case "auds":
		if len(p) < 16 {
			return fmt.Errorf("%w: AVI audio format is too short", ErrMalformed)
		}
		declared = 16
		if st.tag != 0x0001 && len(p) >= 18 {
			declared = 18 + int(binary.LittleEndian.Uint16(p[16:18]))
		}
		if declared > len(p) {
			return fmt.Errorf("%w: AVI WAVEFORMATEX extension runs past the format", ErrMalformed)
		}
	default:
		return fmt.Errorf("%w: AVI format of a %q stream", ErrUnsupported, st.typ)
	}
	out := append([]byte(nil), p[:declared]...)
	if extra := p[declared:]; len(extra) > 0 {
		if st.typ == "vids" {
			switch codec := upperASCII(st.codec); {
			case aviIsMPEG4(codec):
				out = append(out, mpeg4StripUserData(w.j, extra)...)
			case aviIgnoresExtradata(codec):
				w.j.remove(KindUnknownBlock, "codec data after the video format (ignored by decoders)", len(extra))
			default:
				return fmt.Errorf("%w: codec data after the video format of codec %q is not handled", ErrUnsupported, codec)
			}
		} else {
			w.j.remove(KindUnknownBlock, "bytes after the declared audio format", len(extra))
		}
	}
	w.putHeader(c, out)
	return nil
}

// aviAvih writes the main header with its 16 reserved bytes zeroed.
func (w *aviWriter) aviAvih(c aviChunk) {
	p := append([]byte(nil), w.d[c.pos+8:c.pos+8+c.size]...)
	if len(p) >= 56 {
		for i := 40; i < 56; i++ {
			p[i] = 0
		}
	}
	w.putHeader(c, p)
}
