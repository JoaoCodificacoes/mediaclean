package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// mkvCodecPrivateSpecial returns the handler of CodecPrivate for a codec. Vorbis
// and FLAC carry comments and pictures there, so their handlers rebuild the
// data. Every other codec's setup data (AVC or HEVC parameter sets, Opus head,
// the BITMAPINFOHEADER of VFW tracks, AAC config) is kept and listed.
func mkvCodecPrivateSpecial(codec string) func(j *job, body []byte, where string) ([]byte, error) {
	return func(j *job, body []byte, where string) ([]byte, error) {
		switch codec {
		case "A_VORBIS":
			return mkvVorbisPrivate(j, body, where)
		case "A_FLAC":
			return mkvFLACPrivate(j, body, where)
		case "S_TEXT/ASS", "S_TEXT/SSA", "S_ASS", "S_SSA":
			return mkvASSPrivate(j, body, where)
		case "V_MPEG4/ISO/AVC":
			return mkvVideoPrivate(j, body, where, "avcC", codecH264)
		case "V_MPEGH/ISO/HEVC":
			return mkvVideoPrivate(j, body, where, "hvcC", codecH265)
		}
		j.keep(KindStructure, where+": codec setup data kept", 1)
		return body, nil
	}
}

// mkvVorbisPrivate rebuilds the three Vorbis headers stored in CodecPrivate
// (Xiph lacing, identification, comment and setup). The comment header keeps
// its place, but its vendor string and comments are replaced with an empty
// list, so no encoder name survives. The identification and setup headers are
// copied unchanged.
func mkvVorbisPrivate(j *job, body []byte, where string) ([]byte, error) {
	if len(body) < 1 || body[0] != 2 {
		return nil, fmt.Errorf("%w: Vorbis CodecPrivate does not hold three headers", ErrMalformed)
	}
	off := 1
	var sizes [2]int
	for i := range sizes {
		for {
			if off >= len(body) {
				return nil, fmt.Errorf("%w: Vorbis CodecPrivate lacing runs past the data", ErrMalformed)
			}
			b := body[off]
			off++
			sizes[i] += int(b)
			if b != 255 {
				break
			}
		}
	}
	if sizes[0]+sizes[1] > len(body)-off {
		return nil, fmt.Errorf("%w: Vorbis CodecPrivate headers run past the data", ErrMalformed)
	}
	ident := body[off : off+sizes[0]]
	comment := body[off+sizes[0] : off+sizes[0]+sizes[1]]
	setup := body[off+sizes[0]+sizes[1]:]
	vendor, comments, err := vorbisCommentCounts(comment)
	if err != nil {
		return nil, err
	}
	if vendor > 0 {
		j.remove(KindSoftware, where+" Vorbis vendor string", 1)
	}
	if comments > 0 {
		j.remove(KindTags, where+" Vorbis comments", comments)
	}
	newComment := []byte("\x03vorbis")
	newComment = binary.LittleEndian.AppendUint32(newComment, 0)
	newComment = binary.LittleEndian.AppendUint32(newComment, 0)
	newComment = append(newComment, 0x01)

	out := []byte{2}
	out = xiphLace(out, len(ident))
	out = xiphLace(out, len(newComment))
	out = append(out, ident...)
	out = append(out, newComment...)
	out = append(out, setup...)
	j.keep(KindStructure, where+": Vorbis identification and setup headers kept", 1)
	return out, nil
}

// xiphLace appends the Xiph lacing of one packet size.
func xiphLace(dst []byte, n int) []byte {
	for n >= 255 {
		dst = append(dst, 255)
		n -= 255
	}
	return append(dst, byte(n))
}

// vorbisCommentCounts reads a Vorbis comment header and returns the length of
// its vendor string and the number of comments. Bounds are checked on every
// length, so a lying count stops the parse.
func vorbisCommentCounts(p []byte) (int, int, error) {
	if len(p) < 15 || string(p[:7]) != "\x03vorbis" {
		return 0, 0, fmt.Errorf("%w: Vorbis comment header is malformed", ErrMalformed)
	}
	vlen := int(binary.LittleEndian.Uint32(p[7:11]))
	if vlen < 0 || vlen > len(p)-15 {
		return 0, 0, fmt.Errorf("%w: Vorbis vendor length runs past the header", ErrMalformed)
	}
	off := 11 + vlen
	count := int(binary.LittleEndian.Uint32(p[off : off+4]))
	off += 4
	for i := 0; i < count; i++ {
		if off+4 > len(p) {
			return 0, 0, fmt.Errorf("%w: Vorbis comment count runs past the header", ErrMalformed)
		}
		l := int(binary.LittleEndian.Uint32(p[off : off+4]))
		off += 4
		if l < 0 || l > len(p)-off {
			return 0, 0, fmt.Errorf("%w: Vorbis comment runs past the header", ErrMalformed)
		}
		off += l
	}
	return vlen, count, nil
}

// mkvFLACPrivate keeps the STREAMINFO block of a FLAC track's CodecPrivate and
// drops the other metadata blocks (comments, pictures, applications, seek
// tables). Decoding needs only STREAMINFO; the frames are not changed.
func mkvFLACPrivate(j *job, body []byte, where string) ([]byte, error) {
	var prefix []byte
	rest := body
	if bytes.HasPrefix(body, []byte("fLaC")) {
		prefix = []byte("fLaC")
		rest = body[4:]
	}
	var info []byte
	for off := 0; off < len(rest); {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if off+4 > len(rest) {
			return nil, fmt.Errorf("%w: FLAC metadata block header runs past the data", ErrMalformed)
		}
		typ := rest[off] & 0x7F
		n := int(rest[off+1])<<16 | int(rest[off+2])<<8 | int(rest[off+3])
		if n > len(rest)-off-4 {
			return nil, fmt.Errorf("%w: FLAC metadata block runs past the data", ErrMalformed)
		}
		block := rest[off+4 : off+4+n]
		off += 4 + n
		if typ == 0 {
			info = block
			continue
		}
		j.remove(mkvFLACBlockKind(typ), fmt.Sprintf("%s FLAC metadata block type %d", where, typ), 1)
	}
	if info == nil || len(info) != 34 {
		return nil, fmt.Errorf("%w: FLAC CodecPrivate has no STREAMINFO block", ErrMalformed)
	}
	out := append([]byte(nil), prefix...)
	out = append(out, 0x80, byte(len(info)>>16), byte(len(info)>>8), byte(len(info)))
	out = append(out, info...)
	return out, nil
}

// mkvFLACBlockKind maps a FLAC metadata block type to the report kind.
func mkvFLACBlockKind(typ byte) Kind {
	switch typ {
	case 4:
		return KindTags
	case 6:
		return KindCoverArt
	}
	return KindUnknownBlock
}

// assMetadataKeys are the [Script Info] fields that name the script's title,
// original authors, editors and timing sources. Rendering fields (play
// resolution, wrap style, colour matrix, script type) are not listed and stay.
var assMetadataKeys = map[string]bool{
	"title": true, "original script": true, "original translation": true,
	"original editing": true, "original timing": true, "original script checking": true,
	"script updated by": true, "update details": true, "author": true, "license": true,
	"copyright": true, "script": true, "translator": true, "editor": true,
}

// mkvASSPrivate removes the metadata lines of an ASS or SSA script header from
// CodecPrivate. Comment lines (";") and the metadata fields of [Script Info] are
// removed and reported. The styles and the rest of the header are kept, since
// they decide how the subtitles look.
func mkvASSPrivate(j *job, body []byte, where string) ([]byte, error) {
	var out []byte
	inInfo := false
	removedMeta, removedComments := 0, 0
	for len(body) > 0 {
		if err := j.tick(); err != nil {
			return nil, err
		}
		line := body
		rest := []byte(nil)
		if i := bytes.IndexByte(body, '\n'); i >= 0 {
			line = body[:i+1]
			rest = body[i+1:]
		}
		body = rest
		trim := bytes.TrimSpace(line)
		switch {
		case len(trim) > 0 && trim[0] == '[':
			inInfo = strings.EqualFold(string(trim), "[Script Info]")
		case len(trim) > 0 && trim[0] == ';':
			removedComments++
			continue
		case inInfo:
			key := ""
			if i := bytes.IndexByte(trim, ':'); i >= 0 {
				key = strings.ToLower(strings.TrimSpace(string(trim[:i])))
			}
			if assMetadataKeys[key] {
				removedMeta++
				continue
			}
		}
		out = append(out, line...)
	}
	if removedMeta > 0 {
		j.remove(KindAuthor, where+" ASS script information fields", removedMeta)
	}
	if removedComments > 0 {
		j.remove(KindComment, where+" ASS comment lines", removedComments)
	}
	j.keep(KindStructure, where+": ASS styles and rendering header kept", 1)
	return out, nil
}

// mkvVideoPrivate neutralises the SEI units in an avcC or hvcC record stored in
// CodecPrivate. The record has the same layout as the MP4 box, so the MP4 code
// does the work. It runs on a copy, because the input is never changed.
func mkvVideoPrivate(j *job, body []byte, where string, typ string, c nalCodec) ([]byte, error) {
	out := append([]byte(nil), body...)
	if err := neutraliseParameterArrays(j, out, isoBox{typ: typ, start: 0, hdr: 0, end: len(out)}, c); err != nil {
		return nil, err
	}
	return out, nil
}
