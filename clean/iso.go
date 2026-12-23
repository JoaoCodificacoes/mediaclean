package clean

import (
	"fmt"
)

// maxMediaGap is the most media-data bytes that no sample table refers to before
// the file is refused. Muxers leave a few alignment bytes; more than this is not
// explained by alignment and cannot be dropped safely.
const maxMediaGap = 64

// cleanISOBMFF rewrites an ISO base media file (MP4, MOV, M4A, M4V, M4B, 3GP,
// F4V) with the same allow-list for every family member.
//
// Plain files (moov with sample tables) are rebuilt as ftyp, moov, mdat. The
// moov keeps the track structure with times cleared and chunk offsets updated.
// The mdat holds only the chunks that kept tracks refer to, in order, copied
// byte for byte. Metadata tracks (GPS, timed sensors) are removed with their
// samples. Fragmented files keep their moof and mdat boxes as they are, because
// their offsets are relative to the moof; files whose fragments use absolute
// offsets are refused.
func cleanISOBMFF(j *job, data []byte) ([]byte, error) {
	top, trailing, err := parseTopLevel(j, data)
	if err != nil {
		return nil, err
	}
	if trailing > 0 {
		j.remove(KindTrailing, "after the last top-level box", trailing)
	}
	moov, ok := findBox(top, "moov")
	if !ok {
		return nil, fmt.Errorf("%w: no moov box", ErrMalformed)
	}
	if hasBoxType(top, "moof") {
		return cleanFragmented(j, data, top, moov)
	}
	return cleanPlain(j, data, top, moov)
}

// parseTopLevel reads the top-level boxes. Fewer than eight bytes after the last
// box are trailing data and are not a box; a box whose size runs past the file
// is malformed.
func parseTopLevel(j *job, data []byte) ([]isoBox, int, error) {
	var boxes []isoBox
	pos := 0
	for len(data)-pos >= 8 {
		if err := j.tick(); err != nil {
			return nil, 0, err
		}
		size := uint64(be32(data, pos))
		typ := string(data[pos+4 : pos+8])
		hdr := 8
		switch size {
		case 1:
			if len(data)-pos < 16 {
				return nil, 0, fmt.Errorf("%w: short 64-bit box header", ErrMalformed)
			}
			size = be64(data, pos+8)
			hdr = 16
		case 0:
			size = uint64(len(data) - pos)
		}
		if size < uint64(hdr) || size > uint64(len(data)-pos) {
			return nil, 0, fmt.Errorf("%w: top-level box %q size is wrong", ErrMalformed, typ)
		}
		boxes = append(boxes, isoBox{typ: typ, start: pos, hdr: hdr, end: pos + int(size)})
		pos += int(size)
	}
	return boxes, len(data) - pos, nil
}

// hasBoxType reports whether any box in the list has the given type.
func hasBoxType(boxes []isoBox, typ string) bool {
	_, ok := findBox(boxes, typ)
	return ok
}

// cleanPlain handles files whose samples are listed in the moov. Its output is
// ftyp, a rebuilt moov and one rebuilt mdat.
func cleanPlain(j *job, data []byte, top []isoBox, moov isoBox) ([]byte, error) {
	kids, err := parseBoxes(j, data, moov.start+moov.hdr, moov.end, 1)
	if err != nil {
		return nil, err
	}
	tracks, err := readTracks(j, data, kids)
	if err != nil {
		return nil, err
	}
	var mdats []span
	for _, b := range top {
		switch b.typ {
		case "mdat":
			mdats = append(mdats, span{off: uint64(b.start + b.hdr), n: uint64(b.end - b.start - b.hdr)})
		case "free", "skip", "wide":
			j.remove(KindPadding, "top-level "+b.typ+" box", 1)
		case "uuid":
			j.remove(KindXMP, "top-level uuid box (usually XMP)", 1)
		case "meta", "pdin", "sidx", "mfra", "udta":
			j.remove(KindProvenance, "top-level "+b.typ+" box", 1)
		}
	}
	var kept [][]chunkRef
	var keptTracks []*isoTrack
	for _, t := range tracks {
		if t.remove {
			j.remove(t.why, t.reason, 1)
			continue
		}
		kept = append(kept, t.chunks)
		keptTracks = append(keptTracks, t)
		if subtitleHandlers[t.handler] || subtitleEntries[t.entry] {
			j.keep(KindStructure, "subtitle or caption track ("+t.entry+") kept", 1)
		}
	}
	if len(keptTracks) == 0 {
		return nil, fmt.Errorf("%w: no track is kept", ErrMalformed)
	}
	rel, total, err := planPayload(kept, mdats)
	if err != nil {
		return nil, err
	}
	// Media data that no track's sample table refers to is a gap. Small gaps
	// (alignment bytes a muxer leaves) are dropped and reported. A large gap may
	// be audio or video that the cleaner reads the table wrongly for, so the file
	// is refused rather than cut. maxMediaGap is that bound.
	var all [][]chunkRef
	for _, t := range tracks {
		all = append(all, t.chunks)
	}
	gap := mdatTotal(mdats) - referencedBytes(all, mdats)
	if gap > maxMediaGap {
		return nil, fmt.Errorf("%w: %d bytes of media data are not described by any sample table", ErrMalformed, gap)
	}
	if gap > 0 {
		j.remove(KindUnknownBlock, "media data gap that no sample table refers to", int(gap))
	}
	ftyp := []byte(nil)
	if b, ok := findBox(top, "ftyp"); ok {
		ftyp = data[b.start:b.end]
		j.keep(KindStructure, "ftyp brand box", 1)
	}
	mdatHdr := 8
	if total+uint64(mdatHdr) > 0xFFFFFFFF {
		return nil, fmt.Errorf("%w: media data is larger than 4 GiB", ErrLimit)
	}
	// Pass one builds the moov with placeholder offsets to learn its size. The
	// offsets only change values, never widths, so pass two has the same size.
	// Pass one uses a scratch job so no finding is counted twice.
	scratch := newJob(j.ctx, j.opts, j.format)
	placeholder := make([][]uint64, len(keptTracks))
	for i := range keptTracks {
		placeholder[i] = make([]uint64, len(keptTracks[i].chunks))
	}
	moov1, err := buildMoov(scratch, data, moov, keptTracks, placeholder)
	if err != nil {
		return nil, err
	}
	payloadStart := uint64(len(ftyp)+len(moov1)) + uint64(mdatHdr)
	abs := make([][]uint64, len(keptTracks))
	for i := range keptTracks {
		abs[i] = make([]uint64, len(rel[i]))
		for k, r := range rel[i] {
			abs[i][k] = payloadStart + r
		}
	}
	moov2, err := buildMoov(j, data, moov, keptTracks, abs)
	if err != nil {
		return nil, err
	}
	if len(moov2) != len(moov1) {
		return nil, fmt.Errorf("internal error: moov size changed between passes")
	}
	out := make([]byte, 0, len(ftyp)+len(moov2)+mdatHdr+int(total))
	out = append(out, ftyp...)
	out = append(out, moov2...)
	out = appendBE32(out, uint32(mdatHdr+int(total)))
	out = append(out, "mdat"...)
	for _, t := range keptTracks {
		for _, c := range t.chunks {
			if c.size == 0 {
				continue
			}
			// Each chunk lies inside one input media-data span (checked by planPayload).
			src, ok := findSpanData(data, mdats, c)
			if !ok {
				return nil, fmt.Errorf("internal error: chunk not found in media data")
			}
			out = append(out, src...)
		}
	}
	j.keep(KindStructure, "moov track structure and sample tables", len(keptTracks))
	return out, nil
}

// findSpanData returns the bytes of chunk c from the input.
func findSpanData(data []byte, mdats []span, c chunkRef) ([]byte, bool) {
	for _, m := range mdats {
		if m.contains(c.off, c.size) {
			return data[c.off : c.off+c.size], true
		}
	}
	return nil, false
}

// readTracks parses every trak box of the moov.
func readTracks(j *job, data []byte, kids []isoBox) ([]*isoTrack, error) {
	var tracks []*isoTrack
	for _, b := range kids {
		if b.typ != "trak" {
			continue
		}
		t, err := parseTrack(j, data, b)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, t)
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("%w: moov has no track", ErrMalformed)
	}
	chapters := chapterTrackIDs(tracks)
	for _, t := range tracks {
		// A chapter reference that names a picture or sound track is odd and
		// cannot be dropped safely: refuse, so the real media is never lost.
		if chapters[t.id] && (t.handler == "vide" || t.handler == "soun") {
			return nil, fmt.Errorf("%w: chapter reference names picture or sound track %d", ErrUnsupported, t.id)
		}
		t.decideRemoval(chapters[t.id])
	}
	return tracks, nil
}

// cleanFragmented keeps the moof and mdat boxes as they are, in order. It is
// correct only when every track's data offsets are relative to its moof (the
// default-base-is-moof flag) and no track is removed, because removing a track
// would change the fragment layout.
func cleanFragmented(j *job, data []byte, top []isoBox, moov isoBox) ([]byte, error) {
	kids, err := parseBoxes(j, data, moov.start+moov.hdr, moov.end, 1)
	if err != nil {
		return nil, err
	}
	tracks, err := readTracks(j, data, kids)
	if err != nil {
		return nil, err
	}
	for _, t := range tracks {
		if t.remove {
			return nil, fmt.Errorf("%w: metadata track in a fragmented file", ErrUnsupported)
		}
	}
	for _, b := range top {
		if b.typ != "moof" {
			continue
		}
		if err := checkFragmentOffsets(j, data, b); err != nil {
			return nil, err
		}
	}
	ftyp := []byte(nil)
	if b, ok := findBox(top, "ftyp"); ok {
		ftyp = data[b.start:b.end]
	}
	moovOut, err := buildMoov(j, data, moov, tracks, nil)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(data))
	out = append(out, ftyp...)
	out = append(out, moovOut...)
	for _, b := range top {
		switch b.typ {
		case "moof", "mdat":
			out = append(out, data[b.start:b.end]...)
		case "free", "skip", "wide":
			j.remove(KindPadding, "top-level "+b.typ+" box", 1)
		case "sidx", "mfra", "meta", "pdin", "styp":
			j.remove(KindProvenance, "top-level "+b.typ+" box (index or metadata)", 1)
		case "uuid":
			j.remove(KindXMP, "top-level uuid box (usually XMP)", 1)
		}
	}
	j.keep(KindStructure, "fragments (moof and mdat) kept in place", 1)
	return out, nil
}

// checkFragmentOffsets refuses fragments whose data offsets are absolute. Their
// values would point at the old file layout, and the cleaner changes the moov
// size, which moves the fragments.
func checkFragmentOffsets(j *job, data []byte, moof isoBox) error {
	kids, err := parseBoxes(j, data, moof.start+moof.hdr, moof.end, 1)
	if err != nil {
		return err
	}
	for _, traf := range kids {
		if traf.typ != "traf" {
			continue
		}
		tk, err := parseBoxes(j, data, traf.start+traf.hdr, traf.end, 2)
		if err != nil {
			return err
		}
		tfhd, ok := findBox(tk, "tfhd")
		if !ok {
			return fmt.Errorf("%w: traf has no tfhd", ErrMalformed)
		}
		p := tfhd.payload(data)
		if len(p) < 4 {
			return fmt.Errorf("%w: short tfhd", ErrMalformed)
		}
		flags := be32(p, 0) & 0xFFFFFF
		if flags&0x000001 != 0 {
			return fmt.Errorf("%w: absolute data offsets in a fragment", ErrUnsupported)
		}
		if flags&0x020000 == 0 {
			return fmt.Errorf("%w: fragment offsets are not relative to the moof", ErrUnsupported)
		}
	}
	return nil
}
