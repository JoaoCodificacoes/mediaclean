package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// asfVideoType and asfAudioType are the stream type GUIDs of the stream
// properties object, as stored in files.
var (
	asfVideoType = []byte{0xC0, 0xEF, 0x19, 0xBC, 0x4D, 0x5B, 0xCF, 0x11, 0xA8, 0xFD, 0x00, 0x80, 0x5F, 0x5C, 0x44, 0x2B}
	asfAudioType = []byte{0x40, 0x9E, 0x69, 0xF8, 0x4D, 0x5B, 0xCF, 0x11, 0xA8, 0xFD, 0x00, 0x80, 0x5F, 0x5C, 0x44, 0x2B}
)

// asfStreamObject rewrites a stream properties object and returns it with the
// stream it describes. The reserved bytes are written as zero. The type-specific
// data (BITMAPINFOHEADER or WAVEFORMATEX with its extra bytes) and the error
// correction data are checked; the object's length may change when extra bytes
// are dropped.
func asfStreamObject(j *job, obj []byte) ([]byte, asfStream, error) {
	var st asfStream
	if len(obj) < 24+54 {
		return nil, st, fmt.Errorf("%w: ASF stream properties too short", ErrMalformed)
	}
	body := obj[24:]
	tsdLen, _ := asfReadUint(body, 40, 4)
	eccLen, _ := asfReadUint(body, 44, 4)
	if 54+tsdLen+eccLen != uint64(len(body)) {
		return nil, st, fmt.Errorf("%w: ASF stream properties sizes do not add up", ErrMalformed)
	}
	flags, _ := asfReadUint(body, 48, 2)
	st.number = int(flags & 0x7F)
	tsd := body[54 : 54+tsdLen]
	ecc := body[54+tsdLen:]
	var newTSD []byte
	switch {
	case bytes.Equal(body[:16], asfVideoType):
		var err error
		newTSD, st.kind, err = asfVideoFormat(j, tsd)
		if err != nil {
			return nil, st, err
		}
	case bytes.Equal(body[:16], asfAudioType):
		st.kind = "audio"
		newTSD = append([]byte(nil), tsd...)
		j.keep(KindStructure, "ASF audio codec configuration (WMA parameters) kept", 1)
	default:
		st.kind = "other"
		newTSD = append([]byte(nil), tsd...)
		j.keep(KindStructure, "ASF stream of an unrecognised type copied without inspection", 1)
	}
	nb := append([]byte(nil), body[:40]...)
	nb = binary.LittleEndian.AppendUint32(nb, uint32(len(newTSD)))
	nb = binary.LittleEndian.AppendUint32(nb, uint32(len(ecc)))
	nb = append(nb, body[48:50]...)
	nb = append(nb, 0, 0, 0, 0) // reserved, written as zero
	nb = append(nb, newTSD...)
	nb = append(nb, ecc...)
	out := append([]byte(nil), obj[:16]...)
	out = binary.LittleEndian.AppendUint64(out, uint64(24+len(nb)))
	return append(out, nb...), st, nil
}

// asfVideoFormat reads the video type-specific data: an 11-byte Video Media Type
// header (encoded width and height, flags, format data size) followed by the
// format, which is checked by asfVideoBitmap. The header is kept; its format
// data size is updated when the format changes length.
func asfVideoFormat(j *job, tsd []byte) ([]byte, string, error) {
	if len(tsd) < 11 {
		return nil, "", fmt.Errorf("%w: ASF video type-specific data shorter than its header", ErrMalformed)
	}
	fds, _ := asfReadUint(tsd, 9, 2)
	if 11+fds != uint64(len(tsd)) {
		return nil, "", fmt.Errorf("%w: ASF video format data size", ErrMalformed)
	}
	format, kind, err := asfVideoBitmap(j, tsd[11:])
	if err != nil {
		return nil, "", err
	}
	out := append([]byte(nil), tsd[:11]...)
	binary.LittleEndian.PutUint16(out[9:11], uint16(len(format)))
	return append(out, format...), kind, nil
}

// asfVideoBitmap checks the BITMAPINFOHEADER of a video stream, with its palette,
// and handles the bytes after it by the AVI rules: MPEG-4 user data is zeroed,
// H.264 and H.265 SEI is neutralised (Annex B) or the parameter sets are kept,
// extra bytes of codecs that ignore them are dropped, and the extra bytes of a
// codec whose configuration decoders need are kept and listed. Unknown codecs
// with extra bytes are refused. It returns the new format and the stream kind.
func asfVideoBitmap(j *job, tsd []byte) ([]byte, string, error) {
	if len(tsd) < 40 {
		return nil, "", fmt.Errorf("%w: ASF video format shorter than a BITMAPINFOHEADER", ErrMalformed)
	}
	// biSize counts the whole format: the 40-byte header, the palette, then any
	// codec extra bytes. The format must end at biSize.
	biSize, _ := asfReadUint(tsd, 0, 4)
	if biSize < 40 || biSize != uint64(len(tsd)) {
		return nil, "", fmt.Errorf("%w: ASF video format size", ErrMalformed)
	}
	bits, _ := asfReadUint(tsd, 14, 2)
	clr, _ := asfReadUint(tsd, 32, 4)
	pal := uint64(0)
	switch {
	case clr > 0:
		pal = clr * 4
	case bits >= 1 && bits <= 8:
		pal = (uint64(1) << bits) * 4
	}
	if 40+pal > biSize {
		return nil, "", fmt.Errorf("%w: ASF video palette runs past the format", ErrMalformed)
	}
	head := tsd[:40+pal]
	extra := append([]byte(nil), tsd[len(head):]...)
	codec := upperASCII(string(tsd[16:20]))
	out := append([]byte(nil), head...)
	switch {
	case aviIsJPEG(codec):
		if len(extra) > 0 {
			j.remove(KindStructure, "ASF Motion JPEG format extra bytes (decoders ignore them)", 1)
		}
		return out, "jpeg", nil
	case aviIsMPEG4(codec):
		mpeg4ZeroInPlace(j, extra)
		return append(out, extra...), "mpeg4", nil
	case aviIsH264(codec), aviIsHEVC(codec):
		c := codecH264
		if aviIsHEVC(codec) {
			c = codecH265
		}
		kind := "h264"
		if c == codecH265 {
			kind = "hevc"
		}
		if len(extra) == 0 {
			return out, kind, nil
		}
		if bytes.HasPrefix(extra, []byte{0, 0, 1}) || bytes.HasPrefix(extra, []byte{0, 0, 0, 1}) {
			if err := annexBNeutralise(j, extra, c); err != nil {
				return nil, "", err
			}
		} else if extra[0] == 1 {
			j.keep(KindStructure, "ASF H.264 or H.265 configuration record (parameter sets) kept, not inspected", 1)
		} else {
			return nil, "", fmt.Errorf("%w: ASF video format extra bytes of codec %q are not handled", ErrUnsupported, codec)
		}
		return append(out, extra...), kind, nil
	case aviIsWindowsMedia(codec):
		j.keep(KindStructure, fmt.Sprintf("ASF Windows Media video %q copied, not inspected", codec), 1)
		return append(out, extra...), "video", nil
	case aviIsNoTextCodec(codec):
		if len(extra) > 0 {
			return nil, "", fmt.Errorf("%w: ASF video format extra bytes of codec %q are not handled", ErrUnsupported, codec)
		}
		j.keep(KindStructure, fmt.Sprintf("ASF video %q is uncompressed: no place for text, copied", codec), 1)
		return out, "video", nil
	}
	// No cleaner for this codec. Without extra bytes it is copied and listed as
	// not inspected; extra bytes are not known to be safe, so the file is refused.
	if len(extra) > 0 {
		return nil, "", fmt.Errorf("%w: ASF video codec %q has no cleaner and extra bytes", ErrUnsupported, codec)
	}
	j.keep(KindStructure, fmt.Sprintf("ASF video codec %q copied, NOT INSPECTED (no cleaner)", codec), 1)
	return out, "video", nil
}

// aviIsNoTextCodec lists uncompressed video formats: their frames are pixel
// values with no place for text. Compression zero (BI_RGB) is the empty code.
func aviIsNoTextCodec(c string) bool {
	switch c {
	case "\x00\x00\x00\x00", "DIB ", "RAW ", "RGBA", "BGRA", "YUY2", "UYVY", "YVYU", "I420", "IYUV", "YV12", "NV12", "Y800":
		return true
	}
	return false
}

// aviIsWindowsMedia reports whether a fourcc names a Windows Media video codec.
func aviIsWindowsMedia(c string) bool {
	switch c {
	case "WMV1", "WMV2", "WMV3", "WMVA", "WVC1", "WMVP", "WVP2":
		return true
	}
	return false
}

// mpeg4ZeroInPlace zeroes the MPEG-4 Part 2 user data in p, keeping the start
// code. User data that is exactly an encoder name decoders need is kept, by the
// same rule as the AVI cleaner. The length of p does not change.
func mpeg4ZeroInPlace(j *job, p []byte) {
	i := 0
	for {
		k := aviStartCode(p, i)
		if k < 0 {
			return
		}
		if k+3 < len(p) && p[k+3] == 0xB2 {
			end := aviStartCode(p, k+4)
			if end < 0 {
				end = len(p)
			}
			if aviIsEncoderString(bytes.TrimRight(p[k+4:end], "\x00")) {
				j.keep(KindSoftware, "encoder name in MPEG-4 user data, kept because decoders need it", 1)
			} else {
				for x := k + 4; x < end; x++ {
					p[x] = 0
				}
				j.remove(KindUserData, "MPEG-4 user data in a video frame (zeroed in place)", 1)
			}
			i = end
			continue
		}
		i = k + 3
	}
}

// jpegZeroInPlace zeroes the payload of the COM and APP segments of a Motion JPEG
// frame, except APP0 (JFIF) and APP14 (Adobe colour transform), which decoders
// need. Segment lengths do not change. Frames that do not start with SOI are
// refused.
func jpegZeroInPlace(j *job, p []byte) error {
	if len(p) < 4 || p[0] != 0xFF || p[1] != 0xD8 {
		return fmt.Errorf("%w: ASF Motion JPEG frame does not start with SOI", ErrUnsupported)
	}
	i := 2
	for i < len(p) {
		if err := j.tick(); err != nil {
			return err
		}
		if p[i] != 0xFF {
			return fmt.Errorf("%w: JPEG marker expected in ASF frame", ErrMalformed)
		}
		for i < len(p) && p[i] == 0xFF {
			i++
		}
		if i >= len(p) {
			return nil
		}
		m := p[i]
		i++
		if m == 0xD9 {
			return nil
		}
		if m == 0x00 || m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			continue
		}
		if i+2 > len(p) {
			return fmt.Errorf("%w: JPEG segment length runs past the frame", ErrMalformed)
		}
		l := int(binary.BigEndian.Uint16(p[i : i+2]))
		if l < 2 || i+l > len(p) {
			return fmt.Errorf("%w: JPEG segment runs past the frame", ErrMalformed)
		}
		switch {
		case m == 0xDA:
			i = jpegSkipScan(p, i+l)
			continue
		case m == 0xE0 && l > 2+jfifFields+2 && bytes.HasPrefix(p[i+2:], []byte("JFIF\x00")):
			zeroBytes(p[i+2+jfifFields : i+l])
			j.remove(KindThumbnail, "ASF Motion JPEG JFIF thumbnail (zeroed in place)", 1)
		case m == 0xFE:
			zeroBytes(p[i+2 : i+l])
			j.remove(KindComment, "ASF Motion JPEG comment (zeroed in place)", 1)
		case m >= 0xE1 && m <= 0xEF && m != 0xEE:
			zeroBytes(p[i+2 : i+l])
			j.remove(KindUnknownBlock, "ASF Motion JPEG application segment (zeroed in place)", 1)
		}
		i += l
	}
	return nil
}

// jpegSkipScan returns the position of the next marker after the entropy-coded
// data that starts at i.
func jpegSkipScan(p []byte, i int) int {
	for ; i+1 < len(p); i++ {
		if p[i] == 0xFF && p[i+1] != 0x00 && p[i+1] != 0xFF && !(p[i+1] >= 0xD0 && p[i+1] <= 0xD7) {
			return i
		}
	}
	return len(p)
}

// zeroBytes sets every byte of b to zero.
func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// asfSimpleIndex checks a simple index object and returns it with the file ID
// zeroed. Its size must match its entry count, and every entry must name a packet
// of the data and a count within the index's maximum. The index is kept because
// players use it to seek.
func asfSimpleIndex(j *job, obj []byte, packets uint64) ([]byte, error) {
	if len(obj) < 56 {
		return nil, fmt.Errorf("%w: ASF simple index too short", ErrMalformed)
	}
	maxCount, _ := asfReadUint(obj, 48, 4)
	count, _ := asfReadUint(obj, 52, 4)
	if uint64(len(obj)) != 56+6*count {
		return nil, fmt.Errorf("%w: ASF simple index size does not match its entries", ErrMalformed)
	}
	for i := uint64(0); i < count; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		pkt, _ := asfReadUint(obj, int(56+6*i), 4)
		n, _ := asfReadUint(obj, int(60+6*i), 2)
		if pkt == 0xFFFFFFFF {
			continue // an empty entry: no packet
		}
		if pkt >= packets {
			return nil, fmt.Errorf("%w: ASF simple index entry names packet %d of %d", ErrMalformed, pkt, packets)
		}
		if maxCount > 0 && n > maxCount {
			return nil, fmt.Errorf("%w: ASF simple index entry count above its maximum", ErrMalformed)
		}
	}
	out := append([]byte(nil), obj...)
	zeroBytes(out[24:40])
	j.remove(KindProvenance, "ASF simple index: file ID (zeroed)", 1)
	j.keep(KindStructure, "ASF simple index kept (seeking), entries checked", int(count))
	return out, nil
}

// asfTail handles the objects after the data. The simple index is kept; the
// index object is dropped because its layout could not be checked; every other
// object and any trailing bytes are dropped and listed. It returns the kept
// objects in order.
func asfTail(j *job, tail []byte, packets uint64) ([][]byte, error) {
	var kept [][]byte
	p := 0
	for p+24 <= len(tail) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		size, _ := asfReadUint(tail, p+16, 8)
		if size < 24 || size > uint64(len(tail)-p) {
			break
		}
		obj := tail[p : p+int(size)]
		switch name := asfObjectName(obj[:16]); name {
		case "simple index":
			k, err := asfSimpleIndex(j, obj, packets)
			if err != nil {
				return nil, err
			}
			kept = append(kept, k)
		case "index":
			j.remove(KindStructure, "ASF index object (layout not verified), dropped", 1)
		default:
			if name == "" {
				name = "unknown"
			}
			j.remove(KindStructure, "ASF object after the data: "+name, 1)
		}
		p += int(size)
	}
	if p < len(tail) {
		j.remove(KindTrailing, "ASF bytes after the data", len(tail)-p)
	}
	return kept, nil
}
