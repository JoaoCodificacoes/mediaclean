package mediaclean

import "encoding/binary"

// badType is the refusal for a clip we do not fully understand.
func badType() error { return refuse(ReasonBadType) }

// clip is a parsed MP4 with everything the rewrite needs.
type clip struct {
	data       []byte
	ftyp       box
	mdats      []span // mdat payloads, absolute
	mvhd       box
	tracks     []*track
	durationMs int64
}

// track is one trak, with only the boxes the rewrite keeps.
type track struct {
	video         bool
	width, height uint32
	tkhd          box
	elst          *box  // edit list, the only part of edts that is kept
	mediaMs       int64 // length by the sample times, not by what a header claims
	mdhd          box
	hdlr          box
	mediaHdr      box    // vmhd or smhd
	stsd          []byte // rebuilt sample description
	stbl          []box  // kept children, in file order; stco/co64 is rebuilt
	spans         []span
}

// parseClip checks an MP4 against the clip rules in l and collects what the
// rewrite needs. Anything it does not understand is refused.
func parseClip(l Limits, data []byte) (*clip, error) {
	r := &boxReader{lim: l}
	top, err := r.read(data, 0, 0)
	if err != nil {
		return nil, err
	}
	c := &clip{data: data}
	var moov box
	var haveMoov bool
	for _, b := range top {
		switch b.typ {
		case "ftyp":
			if c.ftyp.typ != "" {
				return nil, badType()
			}
			c.ftyp = b
		case "moov":
			if haveMoov {
				return nil, badType()
			}
			moov, haveMoov = b, true
		case "mdat":
			if len(c.mdats) >= maxMdats {
				return nil, badType()
			}
			c.mdats = append(c.mdats, span{off: b.bodyOff(), n: uint64(len(b.body))})
		case "moof", "mvex":
			return nil, badType() // fragmented MP4 is not accepted
		}
	}
	if c.ftyp.typ == "" || !haveMoov || len(c.mdats) == 0 {
		return nil, badType()
	}
	if err := c.parseMoov(r, moov); err != nil {
		return nil, err
	}
	if err := c.checkSpans(); err != nil {
		return nil, err
	}
	return c, nil
}

// parseMoov reads mvhd and the tracks. Other boxes inside moov (udta, meta,
// iods and so on) are dropped by the rewrite, so they are not read here.
func (c *clip) parseMoov(r *boxReader, moov box) error {
	kids, err := r.children(moov, 1)
	if err != nil {
		return err
	}
	traks := 0
	for _, k := range kids {
		switch k.typ {
		case "mvex": // movie fragments: not accepted
			return badType()
		case "trak":
			// Checked before any track's tables are read, so a file cannot make
			// us allocate for many tracks.
			if traks++; traks > maxTracks {
				return badType()
			}
		}
	}
	mvhd, err := findOne(kids, "mvhd")
	if err != nil {
		return err
	}
	c.mvhd = mvhd
	ts, dur, err := parseTimes(mvhd.body)
	if err != nil {
		return err
	}
	if err := r.checkDuration(ts, dur); err != nil {
		return err
	}
	for _, k := range kids {
		if k.typ != "trak" {
			continue
		}
		t, err := parseTrak(r, k)
		if err != nil {
			return err
		}
		c.tracks = append(c.tracks, t)
	}
	c.durationMs = int64(dur * 1000 / uint64(ts))
	if c.durationMs == 0 { // left unset by some writers
		for _, t := range c.tracks {
			c.durationMs = max(c.durationMs, t.mediaMs)
		}
	}
	return c.checkTracks()
}

// checkTracks requires exactly one H.264 video track and at most one AAC audio
// track, and nothing else.
func (c *clip) checkTracks() error {
	var video, audio int
	for _, t := range c.tracks {
		if t.video {
			if t.width == 0 || t.height == 0 {
				return badType()
			}
			video++
		} else {
			audio++
		}
	}
	if video != 1 || audio > 1 {
		return badType()
	}
	return nil
}

// checkSpans verifies that every chunk of every track lies inside one kept
// mdat payload. The rewrite copies only these ranges, so a chunk outside them
// would point at bytes that do not exist in the output.
func (c *clip) checkSpans() error {
	for _, t := range c.tracks {
		for _, s := range t.spans {
			if !c.insideMdat(s) {
				return badType()
			}
		}
	}
	return nil
}

func (c *clip) insideMdat(s span) bool {
	se, ok := s.end()
	if !ok {
		return false
	}
	for _, m := range c.mdats {
		me, ok := m.end()
		if ok && s.off >= m.off && se <= me {
			return true
		}
	}
	return false
}

// parseTimes reads timescale and duration from an mvhd or mdhd payload. Both
// have the same layout, and their time fields sit where zeroTimes expects them.
func parseTimes(body []byte) (uint32, uint64, error) {
	if len(body) < 4 {
		return 0, 0, badType()
	}
	switch body[0] {
	case 0:
		if len(body) < 20 {
			return 0, 0, badType()
		}
		return binary.BigEndian.Uint32(body[12:16]), uint64(binary.BigEndian.Uint32(body[16:20])), nil
	case 1:
		if len(body) < 32 {
			return 0, 0, badType()
		}
		return binary.BigEndian.Uint32(body[20:24]), binary.BigEndian.Uint64(body[24:32]), nil
	}
	return 0, 0, badType()
}

// checkDuration refuses a zero timescale and anything longer than the clip
// limit. The limit is in milliseconds and at most one hour (see Validate), so
// the product below cannot overflow a uint64.
func (r *boxReader) checkDuration(ts uint32, dur uint64) error {
	if ts == 0 {
		return badType()
	}
	if dur > uint64(r.lim.ClipDuration.Milliseconds())*uint64(ts)/1000 {
		return refuse(ReasonTooLong)
	}
	return nil
}

// parseTrak reads one track. It records the boxes to keep and the chunk
// ranges of its samples.
func parseTrak(r *boxReader, trak box) (*track, error) {
	kids, err := r.children(trak, 2)
	if err != nil {
		return nil, err
	}
	t := &track{}
	if t.tkhd, err = findOne(kids, "tkhd"); err != nil {
		return nil, err
	}
	if err := t.readTkhd(r.lim.ClipDim); err != nil {
		return nil, err
	}
	for i := range kids {
		if kids[i].typ != "edts" {
			continue
		}
		edits, err := r.children(kids[i], 3)
		if err != nil {
			return nil, err
		}
		elst, err := findOne(edits, "elst")
		if err != nil || t.elst != nil {
			return nil, badType()
		}
		t.elst = &elst
	}
	mdia, err := findOne(kids, "mdia")
	if err != nil {
		return nil, err
	}
	if err := t.parseMdia(r, mdia); err != nil {
		return nil, err
	}
	return t, nil
}

// readTkhd reads the frame size from tkhd (16.16 fixed point; the integer part
// is kept) and applies the dimension cap.
func (t *track) readTkhd(maxDim int) error {
	body := t.tkhd.body
	if len(body) < 4 {
		return badType()
	}
	var wOff int
	switch body[0] {
	case 0:
		wOff = 76
	case 1:
		wOff = 88
	default:
		return badType()
	}
	if len(body) < wOff+8 {
		return badType()
	}
	t.width = binary.BigEndian.Uint32(body[wOff:wOff+4]) >> 16
	t.height = binary.BigEndian.Uint32(body[wOff+4:wOff+8]) >> 16
	// The 3x3 matrix sits before the size. Phones store portrait video as
	// landscape with a quarter turn, which has zeros where scaling would be.
	m := body[wOff-36:]
	if binary.BigEndian.Uint32(m) == 0 && binary.BigEndian.Uint32(m[16:]) == 0 &&
		binary.BigEndian.Uint32(m[4:]) != 0 {
		t.width, t.height = t.height, t.width
	}
	if int64(t.width) > int64(maxDim) || int64(t.height) > int64(maxDim) {
		return refuse(ReasonTooManyPixels)
	}
	return nil
}

// parseMdia reads the media header, handler and media information, then the
// sample tables.
func (t *track) parseMdia(r *boxReader, mdia box) error {
	kids, err := r.children(mdia, 3)
	if err != nil {
		return err
	}
	if t.mdhd, err = findOne(kids, "mdhd"); err != nil {
		return err
	}
	ts, dur, err := parseTimes(t.mdhd.body)
	if err != nil {
		return err
	}
	if err := r.checkDuration(ts, dur); err != nil {
		return err
	}
	if t.hdlr, err = findOne(kids, "hdlr"); err != nil {
		return err
	}
	handler, err := handlerType(t.hdlr.body)
	if err != nil {
		return err
	}
	minf, err := findOne(kids, "minf")
	if err != nil {
		return err
	}
	return t.parseMinf(r, minf, handler, ts)
}

// handlerType returns the four-character handler type of an hdlr payload. The
// name that follows is free text and is never read.
func handlerType(body []byte) (string, error) {
	if len(body) < 24 {
		return "", badType()
	}
	switch string(body[8:12]) {
	case "vide":
		return "vide", nil
	case "soun":
		return "soun", nil
	}
	return "", badType()
}

// parseMinf reads the media header (vmhd for video, smhd for audio) and the
// sample table. dinf is not read: the rewrite writes its own, so a file cannot
// point a player at media outside itself. The media header must match the handler.
func (t *track) parseMinf(r *boxReader, minf box, handler string, timescale uint32) error {
	kids, err := r.children(minf, 4)
	if err != nil {
		return err
	}
	wantHdr := "smhd"
	if handler == "vide" {
		wantHdr = "vmhd"
	}
	if t.mediaHdr, err = findOne(kids, wantHdr); err != nil {
		return err
	}
	stbl, err := findOne(kids, "stbl")
	if err != nil {
		return err
	}
	return t.parseStbl(r, stbl, handler, timescale)
}

// keptStblTypes are the sample table boxes the output keeps.
var keptStblTypes = map[string]bool{
	"stsd": true, "stts": true, "ctts": true, "cslg": true, "stss": true,
	"sdtp": true, "stsc": true, "stsz": true, "stz2": true, "stco": true,
	"co64": true, "sgpd": true, "sbgp": true,
}

// parseStbl keeps the allowed sample table boxes, checks the codec and derives
// the chunk ranges.
func (t *track) parseStbl(r *boxReader, stbl box, handler string, timescale uint32) error {
	kids, err := r.children(stbl, 5)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if keptStblTypes[k.typ] {
			t.stbl = append(t.stbl, k)
		}
	}
	stsd, err := findOne(kids, "stsd")
	if err != nil {
		return err
	}
	if t.stsd, err = rebuildStsd(r, stsd, handler); err != nil {
		return err
	}
	t.video = handler == "vide"
	sizes, err := readSampleSizes(kids)
	if err != nil {
		return err
	}
	ticks, err := readStts(kids, uint64(len(sizes)))
	if err != nil {
		return err
	}
	if err := r.checkDuration(timescale, ticks); err != nil {
		return err
	}
	t.mediaMs = int64(ticks * 1000 / uint64(timescale))
	offsets, err := readChunkOffsets(kids)
	if err != nil {
		return err
	}
	runs, err := readStsc(kids)
	if err != nil {
		return err
	}
	t.spans, err = chunkSpans(sizes, offsets, runs)
	return err
}
