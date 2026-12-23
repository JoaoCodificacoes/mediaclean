package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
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
//
// The audio region is found by walking the frames (flac_frame.go): each frame's
// header CRC-8, subframes and footer CRC-16 must check out. Bytes before the
// first frame, and bytes after the last one (an ID3v1 or APE tag, or anything
// else), are dropped and reported. A damaged frame, or valid frames after a gap,
// is refused.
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
	pos := start + 4
	var blocks []byte
	lastKept := -1 // offset in blocks of the last kept block header
	keepBlock := func(typ int, body []byte) {
		lastKept = len(blocks)
		blocks = flacBlock(blocks, typ, body)
	}
	var streamInfo []byte
	last, maskKept := false, false
	for !last {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos+4 > len(data) {
			return nil, fmt.Errorf("%w: FLAC metadata runs past the file", ErrMalformed)
		}
		last = data[pos]&0x80 != 0
		typ := int(data[pos] & 0x7F)
		n := int(be24(data[pos+1 : pos+4]))
		if pos+4+n > len(data) {
			return nil, fmt.Errorf("%w: FLAC metadata block is too long", ErrMalformed)
		}
		body := data[pos+4 : pos+4+n]
		pos += 4 + n
		if typ == flacStreamInfo {
			if streamInfo != nil {
				return nil, fmt.Errorf("%w: FLAC has two STREAMINFO blocks", ErrMalformed)
			}
			streamInfo = body
		}
		if typ == flacVorbis && !maskKept && len(streamInfo) >= 14 {
			if mask := flacChannelMask(body, int(streamInfo[12]>>1&7)+1); mask != nil {
				maskKept = true
				j.keep(KindStructure, "FLAC speaker layout number (channel mask)", 1)
				keepBlock(typ, mask)
				flacVorbisTally(j, body, true)
				continue
			}
		}
		if kept, ok := flacKeepBlock(j, typ, body); ok {
			keepBlock(typ, kept)
		}
	}
	if streamInfo == nil {
		return nil, fmt.Errorf("%w: FLAC has no STREAMINFO block", ErrMalformed)
	}
	if len(streamInfo) < 14 {
		return nil, fmt.Errorf("%w: FLAC STREAMINFO is too short", ErrMalformed)
	}
	si := flacStream{bps: int(streamInfo[12]&1)<<4 | int(streamInfo[13]>>4) + 1}
	// The last block of the output carries the last-block flag.
	blocks[lastKept] |= 0x80
	first, end, err := newFLACWalker(j, data, si).walk(pos)
	if err != nil {
		return nil, err
	}
	if first > pos {
		j.remove(KindUnknownBlock, "bytes before the first FLAC frame", first-pos)
	}
	// Tags after the last frame (ID3v1, APE, Lyrics3) are named; any other bytes
	// there are dropped as trailing data.
	tailEnd := removeTail(j, data, end)
	if tailEnd > end {
		j.remove(KindTrailing, "bytes after the last FLAC frame", tailEnd-end)
	}
	out := make([]byte, 0, len(blocks)+(end-first)+4)
	out = append(out, "fLaC"...)
	out = append(out, blocks...)
	out = append(out, data[first:end]...)
	return out, nil
}

// flacKeepBlock applies the metadata policy to one block and reports it. It
// returns the body to write, of the same length, and true when the block is
// kept. Ogg FLAC uses the same policy.
func flacKeepBlock(j *job, typ int, body []byte) ([]byte, bool) {
	switch typ {
	case flacStreamInfo:
		j.keep(KindStructure, "FLAC STREAMINFO", 1)
		return body, true
	case flacSeekTable:
		j.keep(KindStructure, "FLAC seek table", 1)
		return body, true
	case flacCueSheet:
		out, ids, ok := flacScrubCueSheet(body)
		if !ok {
			j.remove(KindUnknownBlock, "FLAC cue sheet that does not parse", 1)
			return nil, false
		}
		if ids > 0 {
			j.remove(KindProvenance, "FLAC cue sheet catalogue number, ISRC codes and reserved bytes", ids)
		}
		j.keep(KindStructure, "FLAC cue sheet (track and index positions)", 1)
		return out, true
	case flacPadding:
		j.remove(KindPadding, "FLAC padding block", 1)
	case flacApp:
		j.remove(KindProvenance, "FLAC application block", 1)
	case flacVorbis:
		flacVorbisTally(j, body, false)
	case flacPicture:
		j.remove(KindCoverArt, "FLAC picture block", 1)
	default:
		j.remove(KindUnknownBlock, "FLAC metadata block type", 1)
	}
	return nil, false
}

// flacScrubCueSheet returns a copy of a cue sheet block with everything but its
// numbers zeroed: the media catalogue number, the ISRC of each track (both name
// a recording) and the reserved bytes. It counts the fields that held data. The
// block must parse to exactly its length.
func flacScrubCueSheet(body []byte) (out []byte, fields int, ok bool) {
	const head, track, index = 396, 36, 12
	if len(body) < head {
		return nil, 0, false
	}
	out = append([]byte(nil), body...)
	zero := func(from, to int) {
		for _, b := range out[from:to] {
			if b != 0 {
				fields++
				break
			}
		}
		clear(out[from:to])
	}
	zero(0, 128) // media catalogue number; 8 bytes of lead-in length follow
	out[136] &= 0x80
	zero(137, 395)
	pos := head
	for t := 0; t < int(body[395]); t++ {
		if pos+track > len(body) {
			return nil, 0, false
		}
		zero(pos+9, pos+21) // ISRC, after the offset and the track number
		out[pos+21] &= 0xC0 // audio and pre-emphasis flags
		zero(pos+22, pos+35)
		n := int(body[pos+35])
		pos += track
		if n > (len(body)-pos)/index {
			return nil, 0, false
		}
		for i := 0; i < n; i++ {
			zero(pos+9, pos+12) // after the offset and the index number
			pos += index
		}
	}
	return out, fields, pos == len(body)
}

// flacMaskTag is the comment that says which speaker each channel belongs to.
const flacMaskTag = "WAVEFORMATEXTENSIBLE_CHANNEL_MASK="

// flacChannelMask returns a Vorbis comment block that holds only the channel
// mask of body, written again from its number, or nil when there is none that
// fits the channel count. Without it a player can send a channel to the wrong
// speaker.
func flacChannelMask(body []byte, channels int) []byte {
	for _, c := range flacComments(body) {
		if len(c) <= len(flacMaskTag) || !strings.EqualFold(c[:len(flacMaskTag)], flacMaskTag) {
			continue
		}
		mask, err := strconv.ParseUint(c[len(flacMaskTag):], 0, 32)
		if err != nil || mask > 0x3FFFF || bits.OnesCount64(mask) != channels {
			return nil
		}
		text := flacMaskTag + "0x" + strconv.FormatUint(mask, 16)
		out := make([]byte, 8, 12+len(text)) // no vendor string, one comment
		out[4] = 1
		out = binary.LittleEndian.AppendUint32(out, uint32(len(text)))
		return append(out, text...)
	}
	return nil
}

// flacComments returns the comments of a Vorbis comment block, up to the first
// one that does not fit.
func flacComments(body []byte) []string {
	if len(body) < 8 {
		return nil
	}
	p := uint64(4) + uint64(le32(body, 0))
	if p+4 > uint64(len(body)) {
		return nil
	}
	count := le32(body, int(p))
	p += 4
	var out []string
	for i := uint32(0); i < count && p+4 <= uint64(len(body)); i++ {
		n := uint64(le32(body, int(p)))
		p += 4
		if n > uint64(len(body))-p {
			break
		}
		out = append(out, string(body[p:p+n]))
		p += n
	}
	return out
}

// flacBlock appends one metadata block with its header. The last-block flag is
// cleared here; cleanFLAC sets it on the final kept block.
func flacBlock(dst []byte, typ int, body []byte) []byte {
	n := len(body)
	dst = append(dst, byte(typ), byte(n>>16), byte(n>>8), byte(n))
	return append(dst, body...)
}

// flacVorbisTally lists a Vorbis comment block. Its vendor string names the
// encoder, and each comment is a user-written tag. maskKept leaves out the first
// channel mask, which the caller has kept.
func flacVorbisTally(j *job, body []byte, maskKept bool) {
	if len(body) < 4 {
		j.remove(KindUnknownBlock, "FLAC Vorbis comment block too short", 1)
		return
	}
	vendorLen := int(le32(body, 0))
	if vendorLen < 0 || vendorLen > len(body)-4 {
		j.remove(KindUnknownBlock, "FLAC Vorbis comment vendor string", 1)
		return
	}
	if vendorLen > 0 {
		j.removeValue(KindSoftware, "FLAC Vorbis comment vendor string", string(body[4:4+vendorLen]))
	}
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
		text := string(body[p : p+n])
		p += n
		if maskKept && len(text) > len(flacMaskTag) && strings.EqualFold(text[:len(flacMaskTag)], flacMaskTag) {
			maskKept = false
			continue
		}
		j.removeValue(KindTags, "FLAC Vorbis comment tag", text)
	}
}

// be24 reads a big-endian three-byte value.
func be24(b []byte) uint32 {
	return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
}
