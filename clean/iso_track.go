package clean

import (
	"fmt"
)

// chunkRef is one chunk of a track: where its samples start in the file and how
// many bytes they fill. Samples are copied per chunk, so a chunk is the unit the
// layout planner moves.
type chunkRef struct {
	off  uint64
	size uint64
}

// isoTrack is what the cleaner needs to know about one track: its id, what it
// is, its chunks, its track references, and whether it is kept.
type isoTrack struct {
	box      isoBox
	id       uint32
	handler  string
	entry    string
	chunks   []chunkRef
	wide64   bool     // the track uses co64 (64-bit chunk offsets)
	perChunk []int    // samples in each chunk, in chunk order
	sizes    []uint64 // size of every sample, in sample order
	codec    nalCodec // H.264 or H.265: its NAL units are inspected
	nalSize  int      // length-prefix size of the NAL units (1 to 4)
	refs     []trackRef
	remove   bool
	why      Kind
	reason   string
}

// trackRef is one tref child: its type (chap, subt, hint, ...) and the track ids
// it names.
type trackRef struct {
	typ string
	ids []uint32
}

// metadataEntries are sample entries that carry timed metadata rather than
// audio or video (GPS, telemetry, device timecode). A track with one of these is
// removed with its samples, whatever its handler says.
var metadataEntries = map[string]Kind{
	"gpmd": KindGPS,
	"camm": KindGPS,
	"mebx": KindProvenance,
	"mett": KindProvenance,
	"metx": KindProvenance,
	"meta": KindProvenance,
	"fdsc": KindProvenance,
	"tmcd": KindProvenance,
}

// subtitleEntries are the text sample entries that are real subtitles. A text
// handler with any other sample entry (QuickTime chapter text, "text") is not
// kept.
var subtitleEntries = map[string]bool{
	"tx3g": true, "wvtt": true, "stpp": true, "sbtt": true,
}

// subtitleHandlers are handler types that carry subtitles or closed captions.
var subtitleHandlers = map[string]bool{"sbtl": true, "subt": true, "clcp": true}

// parseTrack reads one trak box. It fills the track id, handler, sample entry
// type, and the chunk table, and refuses encrypted tracks and external data
// references, which the cleaner cannot check.
func parseTrack(j *job, data []byte, trak isoBox) (*isoTrack, error) {
	kids, err := parseBoxes(j, data, trak.start+trak.hdr, trak.end, 1)
	if err != nil {
		return nil, err
	}
	t := &isoTrack{box: trak}
	tkhd, ok := findBox(kids, "tkhd")
	if !ok {
		return nil, fmt.Errorf("%w: track has no tkhd", ErrMalformed)
	}
	tp := tkhd.payload(data)
	if len(tp) < 4 {
		return nil, fmt.Errorf("%w: short tkhd", ErrMalformed)
	}
	idOff := 12
	if tp[0] == 1 {
		idOff = 20
	}
	if idOff+4 > len(tp) {
		return nil, fmt.Errorf("%w: short tkhd", ErrMalformed)
	}
	t.id = be32(tp, idOff)

	mdia, ok := findBox(kids, "mdia")
	if !ok {
		return nil, fmt.Errorf("%w: track has no mdia", ErrMalformed)
	}
	mkids, err := parseBoxes(j, data, mdia.start+mdia.hdr, mdia.end, 2)
	if err != nil {
		return nil, err
	}
	if hdlr, ok := findBox(mkids, "hdlr"); ok {
		hp := hdlr.payload(data)
		if len(hp) >= 12 {
			t.handler = string(hp[8:12])
		}
	}
	minf, ok := findBox(mkids, "minf")
	if !ok {
		return nil, fmt.Errorf("%w: track has no minf", ErrMalformed)
	}
	inner, err := parseBoxes(j, data, minf.start+minf.hdr, minf.end, 3)
	if err != nil {
		return nil, err
	}
	if err := checkDataRefs(j, data, inner); err != nil {
		return nil, err
	}
	stbl, ok := findBox(inner, "stbl")
	if !ok {
		return nil, fmt.Errorf("%w: track has no sample table", ErrMalformed)
	}
	tbl, err := parseBoxes(j, data, stbl.start+stbl.hdr, stbl.end, 4)
	if err != nil {
		return nil, err
	}
	if err := t.readSampleEntry(j, data, tbl); err != nil {
		return nil, err
	}
	if err := t.readChunks(j, data, tbl); err != nil {
		return nil, err
	}
	if err := t.readTrefs(j, data, kids); err != nil {
		return nil, err
	}
	return t, nil
}

// readTrefs reads the track reference box (tref), if any. Each child names a
// reference type and a list of track ids, four bytes each.
func (t *isoTrack) readTrefs(j *job, data []byte, kids []isoBox) error {
	tref, ok := findBox(kids, "tref")
	if !ok {
		return nil
	}
	refs, err := parseBoxes(j, data, tref.start+tref.hdr, tref.end, 2)
	if err != nil {
		return err
	}
	for _, r := range refs {
		if err := j.tick(); err != nil {
			return err
		}
		p := r.payload(data)
		if len(p)%4 != 0 {
			return fmt.Errorf("%w: track reference %q is not a list of track ids", ErrMalformed, r.typ)
		}
		ids := make([]uint32, len(p)/4)
		for i := range ids {
			ids[i] = be32(p, 4*i)
		}
		t.refs = append(t.refs, trackRef{typ: r.typ, ids: ids})
	}
	return nil
}

// readSampleEntry reads the first sample description type and refuses
// encrypted sample entries (encv, enca, enct, encs), which hide the codec data.
func (t *isoTrack) readSampleEntry(j *job, data []byte, tbl []isoBox) error {
	stsd, ok := findBox(tbl, "stsd")
	if !ok {
		return fmt.Errorf("%w: track has no stsd", ErrMalformed)
	}
	sp := stsd.payload(data)
	if len(sp) < 16 {
		return fmt.Errorf("%w: short stsd", ErrMalformed)
	}
	n := be32(sp, 4)
	if n == 0 {
		return fmt.Errorf("%w: track has no sample entry", ErrMalformed)
	}
	pos := 8
	for i := uint32(0); i < n; i++ {
		if err := j.tick(); err != nil {
			return err
		}
		if pos+8 > len(sp) {
			return fmt.Errorf("%w: stsd entry runs past the box", ErrMalformed)
		}
		size := int(be32(sp, pos))
		if size < 8 || size > len(sp)-pos {
			return fmt.Errorf("%w: stsd entry size is wrong", ErrMalformed)
		}
		typ := string(sp[pos+4 : pos+8])
		switch typ {
		case "encv", "enca", "enct", "encs", "sinf":
			return fmt.Errorf("%w: encrypted sample entry", ErrEncrypted)
		}
		if i == 0 {
			t.entry = typ
			if t.handler == "vide" {
				if err := t.readNALLayout(j, sp, pos, size); err != nil {
					return err
				}
			}
			// A QuickTime sound description of version 1 or 2 changes how many
			// bytes a sample has, so the stored sample sizes do not give the chunk
			// sizes. Such a track is refused rather than guessed at: a wrong size
			// would drop audio from the output.
			if t.handler == "soun" && size >= 18 {
				if v := be16mustOK(sp, pos+16); (v == 1 || v == 2) && pcmSampleEntries[typ] {
					return fmt.Errorf("%w: QuickTime version %d PCM sound description (sample sizes depend on its fields)", ErrUnsupported, v)
				}
			}
		}
		pos += size
	}
	return nil
}

// readChunks builds the chunk table from the chunk offsets (stco or co64), the
// chunk-to-sample map (stsc) and the sample sizes (stsz or stz2).
func (t *isoTrack) readChunks(j *job, data []byte, tbl []isoBox) error {
	stco, hasStco := findBox(tbl, "stco")
	co64, hasCo64 := findBox(tbl, "co64")
	var offsets []uint64
	switch {
	case hasCo64:
		t.wide64 = true
		offsets = readOffsets(co64.payload(data), 8)
	case hasStco:
		offsets = readOffsets(stco.payload(data), 4)
	default:
		return fmt.Errorf("%w: track has no chunk offsets", ErrMalformed)
	}
	if offsets == nil && (hasStco || hasCo64) {
		return fmt.Errorf("%w: chunk offset table is malformed", ErrMalformed)
	}
	if err := j.tick(); err != nil {
		return err
	}
	stsc, ok := findBox(tbl, "stsc")
	if !ok {
		return fmt.Errorf("%w: track has no stsc", ErrMalformed)
	}
	perChunk, err := samplesPerChunk(stsc.payload(data), len(offsets))
	if err != nil {
		return err
	}
	sizes, err := readSampleSizes(j, data, tbl)
	if err != nil {
		return err
	}
	chunkSizes, err := chunkByteSizes(perChunk, sizes)
	if err != nil {
		return err
	}
	t.perChunk = perChunk
	t.sizes = sizes
	t.chunks = make([]chunkRef, len(offsets))
	for i := range offsets {
		t.chunks[i] = chunkRef{off: offsets[i], size: chunkSizes[i]}
	}
	return nil
}

// readOffsets reads an offset table: a version and flags word, an entry count,
// then entries of width bytes. It returns nil when the table is too short.
func readOffsets(p []byte, width int) []uint64 {
	if len(p) < 8 {
		return nil
	}
	n := int(be32(p, 4))
	if n < 0 || n > (len(p)-8)/width {
		return nil
	}
	out := make([]uint64, n)
	for i := 0; i < n; i++ {
		at := 8 + i*width
		if width == 8 {
			out[i] = be64(p, at)
		} else {
			out[i] = uint64(be32(p, at))
		}
	}
	return out
}

// samplesPerChunk expands the stsc runs into a count of samples for each chunk.
// Each run starts at a chunk number after the one before it, and the first run
// starts at chunk 1. A run covers the chunks up to the next run's first chunk.
func samplesPerChunk(p []byte, chunks int) ([]int, error) {
	if len(p) < 8 {
		return nil, fmt.Errorf("%w: short stsc", ErrMalformed)
	}
	n := int(be32(p, 4))
	if n < 0 || n > (len(p)-8)/12 {
		return nil, fmt.Errorf("%w: stsc entry count is wrong", ErrMalformed)
	}
	out := make([]int, chunks)
	if n == 0 {
		if chunks > 0 {
			return nil, fmt.Errorf("%w: chunks without a sample map", ErrMalformed)
		}
		return out, nil
	}
	prevFirst := 0
	for i := 0; i < n; i++ {
		first := int(be32(p, 8+i*12))
		spc := int(be32(p, 12+i*12))
		if first < 1 || (i == 0 && first != 1) || first <= prevFirst {
			return nil, fmt.Errorf("%w: stsc runs are not in order", ErrMalformed)
		}
		last := chunks
		if i+1 < n {
			last = int(be32(p, 8+(i+1)*12)) - 1
		}
		for c := first; c <= last && c <= chunks; c++ {
			out[c-1] = spc
		}
		prevFirst = first
	}
	return out, nil
}

// readSampleSizes returns the size of every sample in the track, from stsz or
// stz2. The count is limited by the entry limit before anything is allocated.
func readSampleSizes(j *job, data []byte, tbl []isoBox) ([]uint64, error) {
	if stsz, ok := findBox(tbl, "stsz"); ok {
		p := stsz.payload(data)
		if len(p) < 12 {
			return nil, fmt.Errorf("%w: short stsz", ErrMalformed)
		}
		uniform := be32(p, 4)
		count := int(be32(p, 8))
		if err := checkSampleCount(j, count); err != nil {
			return nil, err
		}
		if uniform == 0 && 12+4*count > len(p) {
			return nil, fmt.Errorf("%w: stsz runs past the box", ErrMalformed)
		}
		out := make([]uint64, count)
		for i := range out {
			if uniform != 0 {
				out[i] = uint64(uniform)
				continue
			}
			if 12+4*(i+1) > len(p) {
				return nil, fmt.Errorf("%w: stsz runs past the box", ErrMalformed)
			}
			out[i] = uint64(be32(p, 12+4*i))
		}
		return out, nil
	}
	if stz2, ok := findBox(tbl, "stz2"); ok {
		return readStz2(j, stz2.payload(data))
	}
	return nil, fmt.Errorf("%w: track has no sample sizes", ErrMalformed)
}

// maxSamples bounds the number of samples in one track. Two hours of 60 frames a
// second is about 430,000 samples, so the bound is far above real files while
// keeping the size table within memory.
const maxSamples = 1 << 23

// checkSampleCount refuses a sample count above maxSamples. The per-entry table
// bounds are checked by the callers, which know the entry width.
func checkSampleCount(j *job, count int) error {
	if count < 0 || count > maxSamples {
		return fmt.Errorf("%w: sample count %d is too large", ErrLimit, count)
	}
	// A table of equal sizes is a few bytes in the file and eight bytes a sample here,
	// and a file can have thousands of tracks.
	return j.reuse(int64(8 * count))
}

// readStz2 reads the compact sample size table. Its field size is 4, 8 or 16
// bits; 4-bit entries are two to a byte, high nibble first.
func readStz2(j *job, p []byte) ([]uint64, error) {
	if len(p) < 12 {
		return nil, fmt.Errorf("%w: short stz2", ErrMalformed)
	}
	field := int(p[7])
	count := int(be32(p, 8))
	if err := checkSampleCount(j, count); err != nil {
		return nil, err
	}
	out := make([]uint64, count)
	switch field {
	case 16:
		if 12+2*count > len(p) {
			return nil, fmt.Errorf("%w: stz2 runs past the box", ErrMalformed)
		}
		for i := range out {
			out[i] = uint64(be16mustOK(p, 12+2*i))
		}
	case 8:
		if 12+count > len(p) {
			return nil, fmt.Errorf("%w: stz2 runs past the box", ErrMalformed)
		}
		for i := range out {
			out[i] = uint64(p[12+i])
		}
	case 4:
		if 12+(count+1)/2 > len(p) {
			return nil, fmt.Errorf("%w: stz2 runs past the box", ErrMalformed)
		}
		for i := range out {
			b := p[12+i/2]
			if i%2 == 0 {
				out[i] = uint64(b >> 4)
			} else {
				out[i] = uint64(b & 0x0F)
			}
		}
	default:
		return nil, fmt.Errorf("%w: stz2 field size %d", ErrUnsupported, field)
	}
	return out, nil
}

// chunkByteSizes sums consecutive sample sizes into one size per chunk. A
// sample map that asks for more samples than exist is malformed.
func chunkByteSizes(perChunk []int, sizes []uint64) ([]uint64, error) {
	out := make([]uint64, len(perChunk))
	next := 0
	for c, n := range perChunk {
		var sum uint64
		for k := 0; k < n; k++ {
			if next >= len(sizes) {
				return nil, fmt.Errorf("%w: sample map asks for more samples than exist", ErrMalformed)
			}
			sum += sizes[next]
			next++
		}
		out[c] = sum
	}
	return out, nil
}

// checkDataRefs refuses a track whose media lives in another file. The cleaner
// can only rewrite media that is inside the file it reads.
func checkDataRefs(j *job, data []byte, minf []isoBox) error {
	dinf, ok := findBox(minf, "dinf")
	if !ok {
		return nil
	}
	kids, err := parseBoxes(j, data, dinf.start+dinf.hdr, dinf.end, 4)
	if err != nil {
		return err
	}
	dref, ok := findBox(kids, "dref")
	if !ok {
		return nil
	}
	p := dref.payload(data)
	if len(p) < 8 {
		return fmt.Errorf("%w: short dref", ErrMalformed)
	}
	n := int(be32(p, 4))
	pos := 8
	for i := 0; i < n; i++ {
		if err := j.tick(); err != nil {
			return err
		}
		if pos+12 > len(p) {
			return fmt.Errorf("%w: dref entry runs past the box", ErrMalformed)
		}
		size := int(be32(p, pos))
		if size < 12 || size > len(p)-pos {
			return fmt.Errorf("%w: dref entry size is wrong", ErrMalformed)
		}
		flags := be32(p, pos+8)
		if flags&1 == 0 {
			return fmt.Errorf("%w: media stored in another file", ErrUnsupported)
		}
		pos += size
	}
	return nil
}

// decideRemoval marks the tracks that are not kept. The rule is an allow-list by
// handler and sample entry together:
//   - a chapter track (named by a tref chap reference from another track) is
//     removed: its text is a title, and no player needs the track;
//   - a sample entry of timed metadata (GPS, telemetry, timecode) is removed,
//     whatever the handler says;
//   - video ("vide") and sound ("soun") tracks are kept;
//   - subtitle and caption handlers are kept, and a text track only when its
//     sample entry is a subtitle format;
//   - every other handler (meta, data, hint, text with chapter entries, ...) is
//     removed, so an unknown kind of track is never copied unexamined.
//
// Removal is decided by the caller, which knows every track's references.
func (t *isoTrack) decideRemoval(chapter bool) {
	if chapter {
		t.remove, t.why, t.reason = true, KindComment, "chapter track (named by a tref chap reference)"
		return
	}
	if k, ok := metadataEntries[t.entry]; ok {
		t.remove, t.why, t.reason = true, k, "timed metadata track "+t.entry
		return
	}
	switch {
	case t.handler == "vide" || t.handler == "soun":
		return
	case subtitleHandlers[t.handler]:
		return
	case t.handler == "text" && subtitleEntries[t.entry]:
		return
	case t.handler == "text":
		t.remove, t.why, t.reason = true, KindComment, "text track that is not a subtitle ("+t.entry+")"
	case t.handler == "meta" || t.handler == "data":
		t.remove, t.why, t.reason = true, KindProvenance, "metadata track (handler "+t.handler+")"
	default:
		t.remove, t.why, t.reason = true, KindUnknownBlock, "track with handler "+t.handler+" (not video, audio or subtitles)"
	}
}

// chapterTrackIDs returns the ids named by a tref chap reference in any track.
func chapterTrackIDs(tracks []*isoTrack) map[uint32]bool {
	out := make(map[uint32]bool)
	for _, t := range tracks {
		for _, r := range t.refs {
			if r.typ != "chap" {
				continue
			}
			for _, id := range r.ids {
				out[id] = true
			}
		}
	}
	return out
}

// readNALLayout reads the NAL unit length size from the avcC or hvcC box of a
// video sample entry that holds length-prefixed H.264 or H.265. The entry is
// data[pos:pos+size] in the stsd payload sp.
func (t *isoTrack) readNALLayout(j *job, sp []byte, pos, size int) error {
	t.codec = codecForEntry(t.entry)
	if t.codec == codecNone {
		return nil
	}
	if pos+86 > pos+size {
		return fmt.Errorf("%w: short video sample entry", ErrMalformed)
	}
	kids, err := parseBoxes(j, sp, pos+86, pos+size, 2)
	if err != nil {
		return err
	}
	name := "avcC"
	if t.codec == codecH265 {
		name = "hvcC"
	}
	box, ok := findBox(kids, name)
	if !ok {
		return fmt.Errorf("%w: video sample entry has no %s", ErrMalformed, name)
	}
	p := box.payload(sp)
	at := 4
	if t.codec == codecH265 {
		at = 21
	}
	if len(p) <= at {
		return fmt.Errorf("%w: short %s", ErrMalformed, name)
	}
	t.nalSize = int(p[at]&3) + 1
	return nil
}
