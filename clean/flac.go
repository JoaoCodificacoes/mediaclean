package clean

import (
	"bytes"
	"fmt"
)

// FLAC metadata block types (FLAC format specification).
const (
	flacStreamInfo = 0
	flacPadding    = 1
	flacApp        = 2
	flacSeekTable  = 3
	flacVorbis     = 4
	flacCueSheet   = 5
	flacPicture    = 6
)

// cleanFLAC keeps the stream information, seek table and cue sheet, and drops
// the Vorbis comment (tags and vendor string), pictures, application blocks,
// padding and unknown blocks. The audio frames are copied byte for byte.
// Bytes before the first frame and an ID3 tag or other tail after the audio
// are dropped and reported.
//
// Limit: frames are not parsed one by one. The audio region runs from the first
// frame sync word to the start of the tail. A valid FLAC stream has no gaps in
// that region; the decoder check (flac -t) in the gates confirms it.
func cleanFLAC(j *job, data []byte) ([]byte, error) {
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
	if len(data) < start+4 || string(data[start:start+4]) != "fLaC" {
		return nil, fmt.Errorf("%w: missing fLaC marker", ErrMalformed)
	}
	end := removeTail(j, data, start+4)
	pos := start + 4
	var blocks []byte
	lastKept := -1 // offset in blocks of the last kept block header
	keepBlock := func(typ int, body []byte) {
		lastKept = len(blocks)
		blocks = flacBlock(blocks, typ, body)
	}
	sawStreamInfo, last := false, false
	for !last {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos+4 > end {
			return nil, fmt.Errorf("%w: FLAC metadata runs past the file", ErrMalformed)
		}
		last = data[pos]&0x80 != 0
		typ := int(data[pos] & 0x7F)
		n := int(be24(data[pos+1 : pos+4]))
		if pos+4+n > end {
			return nil, fmt.Errorf("%w: FLAC metadata block is too long", ErrMalformed)
		}
		body := data[pos+4 : pos+4+n]
		pos += 4 + n
		switch typ {
		case flacStreamInfo:
			sawStreamInfo = true
			keepBlock(typ, body)
			j.keep(KindStructure, "FLAC STREAMINFO", 1)
		case flacSeekTable:
			keepBlock(typ, body)
			j.keep(KindStructure, "FLAC seek table", 1)
		case flacCueSheet:
			keepBlock(typ, body)
			j.keep(KindStructure, "FLAC cue sheet (may hold ISRC codes; kept as part of the structure)", 1)
		case flacPadding:
			j.remove(KindPadding, "FLAC padding block", 1)
		case flacApp:
			j.remove(KindProvenance, "FLAC application block", 1)
		case flacVorbis:
			flacVorbisTally(j, body)
		case flacPicture:
			j.remove(KindCoverArt, "FLAC picture block", 1)
		default:
			j.remove(KindUnknownBlock, "FLAC metadata block type", 1)
		}
	}
	if !sawStreamInfo {
		return nil, fmt.Errorf("%w: FLAC has no STREAMINFO block", ErrMalformed)
	}
	// The last block of the output carries the last-block flag.
	blocks[lastKept] |= 0x80
	first := flacFirstFrame(data, pos, end)
	if first < 0 {
		return nil, fmt.Errorf("%w: FLAC has no audio frames", ErrMalformed)
	}
	if first > pos {
		j.remove(KindUnknownBlock, "bytes before the first FLAC frame", first-pos)
	}
	out := make([]byte, 0, len(blocks)+(end-first)+4)
	out = append(out, "fLaC"...)
	out = append(out, blocks...)
	out = append(out, data[first:end]...)
	return out, nil
}

// flacBlock appends one metadata block with its header. The last-block flag is
// cleared here; cleanFLAC sets it on the final kept block.
func flacBlock(dst []byte, typ int, body []byte) []byte {
	n := len(body)
	dst = append(dst, byte(typ), byte(n>>16), byte(n>>8), byte(n))
	return append(dst, body...)
}

// flacVorbisTally lists a Vorbis comment block. Its vendor string names the
// encoder, and each comment is a user-written tag.
func flacVorbisTally(j *job, body []byte) {
	if len(body) < 4 {
		j.remove(KindUnknownBlock, "FLAC Vorbis comment block too short", 1)
		return
	}
	vendorLen := int(le32(body, 0))
	if vendorLen < 0 || vendorLen > len(body)-4 {
		j.remove(KindUnknownBlock, "FLAC Vorbis comment vendor string", 1)
		return
	}
	j.removeValue(KindSoftware, "FLAC Vorbis comment vendor string", string(body[4:4+vendorLen]))
	p := 4 + vendorLen
	if p+4 > len(body) {
		return
	}
	count := int(le32(body, p))
	p += 4
	for i := 0; i < count && p+4 <= len(body); i++ {
		n := int(le32(body, p))
		p += 4
		if n < 0 || n > len(body)-p {
			return
		}
		j.removeValue(KindTags, "FLAC Vorbis comment tag", string(body[p:p+n]))
		p += n
	}
}

// flacFirstFrame returns the offset of the first frame sync word at or after
// pos, or -1 when none lies before end. Frame headers start with 0xFFF8 (fixed
// block size) or 0xFFF9 (variable block size).
func flacFirstFrame(data []byte, pos, end int) int {
	for p := pos; p+1 < end; p++ {
		if data[p] == 0xFF && (data[p+1] == 0xF8 || data[p+1] == 0xF9) {
			return p
		}
	}
	return -1
}

// be24 reads a big-endian three-byte value.
func be24(b []byte) uint32 {
	return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
}
