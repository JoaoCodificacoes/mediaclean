package clean

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// cleanMatroska rewrites a Matroska or WebM file. The EBML header, the Segment
// Info, the track description and the frames are kept (frames byte for byte).
// Tags, chapters, titles, dates, the writing application, segment UIDs, track
// names, Void and CRC elements, unknown elements and bytes after the Segment
// are removed and listed. SeekHead and Cues are rebuilt so that every offset
// points at the rewritten clusters. Attachments are kept only when the file has
// ASS or SSA subtitles and the attachment is a font they need.
func cleanMatroska(j *job, data []byte) ([]byte, error) {
	doc, err := mkvParse(j, data)
	if err != nil {
		return nil, err
	}
	st := newMKVState(j, doc)
	if err := st.scanTracks(doc); err != nil {
		return nil, err
	}
	header, err := mkvFilter(j, doc.header.body, mkvHeaderKids(), "Matroska EBML header")
	if err != nil {
		return nil, err
	}
	if err := st.writeSegment(doc); err != nil {
		return nil, err
	}
	if doc.trailing > 0 {
		j.remove(KindTrailing, "after the Matroska Segment", doc.trailing)
	}
	out := appendEBML(nil, mkvEBML, header)
	out = appendEBMLFixed(out, mkvSegment, st.body)
	j.keep(KindStructure, "Matroska frames, copied byte for byte", st.blocks)
	return out, nil
}

// mkvDoc is a parsed Matroska file: the EBML header, the Segment's children
// with their offsets in the file, and the number of bytes after the Segment.
type mkvDoc struct {
	header   ebmlElement
	segStart int // offset of the first byte of the Segment's data
	children []ebmlElement
	trailing int
}

// mkvParse reads the top level of a Matroska file. Only one Segment is allowed.
// An unknown-size Segment runs to the end of the file. A Cluster of unknown
// size ends at the next Segment-level element.
func mkvParse(j *job, data []byte) (*mkvDoc, error) {
	header, err := ebmlNext(data, 0)
	if err != nil || header.id != mkvEBML {
		return nil, fmt.Errorf("%w: missing EBML header", ErrMalformed)
	}
	off := header.end
	id, idLen, err := ebmlReadID(data, off)
	if err != nil || id != mkvSegment {
		return nil, fmt.Errorf("%w: no Segment after the EBML header", ErrMalformed)
	}
	size, sizeLen, unknown, err := ebmlReadSize(data, off+idLen)
	if err != nil {
		return nil, err
	}
	segStart := off + idLen + sizeLen
	segEnd := len(data)
	if !unknown {
		if size > uint64(len(data)-segStart) {
			return nil, fmt.Errorf("%w: Segment runs past the end of the file", ErrMalformed)
		}
		segEnd = segStart + int(size)
	}
	children, err := mkvChildren(j, data[:segEnd], segStart)
	if err != nil {
		return nil, err
	}
	doc := &mkvDoc{header: header, segStart: segStart, children: children, trailing: len(data) - segEnd}
	if doc.trailing > 0 {
		if rid, _, err := ebmlReadID(data, segEnd); err == nil && rid == mkvSegment {
			return nil, fmt.Errorf("%w: more than one Matroska Segment", ErrUnsupported)
		}
	}
	return doc, nil
}

// mkvChildren reads the elements in b from off to the end of b. b is a prefix of
// the file, so the offsets it reports are offsets in the file. Any element that
// cannot be read is an error: bytes that do not parse may hold frames, so they
// are never dropped silently.
func mkvChildren(j *job, b []byte, off int) ([]ebmlElement, error) {
	var out []ebmlElement
	for off < len(b) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		id, idLen, err := ebmlReadID(b, off)
		if err != nil {
			return nil, err
		}
		_, sizeLen, unknown, err := ebmlReadSize(b, off+idLen)
		if err != nil {
			return nil, err
		}
		if !unknown {
			e, err := ebmlNext(b, off)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
			off = e.end
			continue
		}
		if id != mkvCluster {
			return nil, fmt.Errorf("%w: element %X has unknown size", ErrMalformed, id)
		}
		dataStart := off + idLen + sizeLen
		end, err := mkvClusterEnd(j, b, dataStart)
		if err != nil {
			return nil, err
		}
		out = append(out, ebmlElement{id: id, start: off, body: b[dataStart:end], dataStart: dataStart, end: end, unknownSize: true})
		off = end
	}
	return out, nil
}

// mkvClusterEnd finds the end of a Cluster of unknown size that starts at off:
// the first byte of the next Segment-level element, or the end of b.
func mkvClusterEnd(j *job, b []byte, off int) (int, error) {
	for off < len(b) {
		if err := j.tick(); err != nil {
			return 0, err
		}
		id, _, err := ebmlReadID(b, off)
		if err != nil {
			return 0, err
		}
		if mkvLevelOne[id] {
			return off, nil
		}
		e, err := ebmlNext(b, off)
		if err != nil {
			return 0, err
		}
		off = e.end
	}
	return off, nil
}

// mkvTrack is what the cleaner needs to know about one track.
type mkvTrack struct {
	codec  string
	typ    uint64
	number uint64
	priv   []byte
}

// mkvState is the state of one cleaning run: the output segment body being
// written, the cluster offsets (old and new), and the values that must be
// patched once every cluster is placed.
type mkvState struct {
	j           *job
	body        []byte            // Segment content being written
	oldClusters map[uint64]bool   // cluster offsets in the input, relative to the Segment data
	newClusters map[uint64]uint64 // the same clusters in the output
	segStart    int
	tracks      map[uint64]mkvTrack
	hasASS      bool
	blocks      int
	noted       map[uint64]bool   // tracks already listed as uninspected
	positions   map[uint32]uint64 // output offsets of the elements SeekHead points at
	patches     []mkvPatch
}

// mkvPatch is an eight-byte value in body to fill in once the layout is known.
// A seek patch points at the output position of target; a cluster patch at the
// output position of the cluster that was at old.
type mkvPatch struct {
	at     int
	seek   bool
	target uint32
	old    uint64
}

// newMKVState prepares the state for a file and records every cluster offset.
func newMKVState(j *job, doc *mkvDoc) *mkvState {
	st := &mkvState{
		j:           j,
		segStart:    doc.segStart,
		oldClusters: map[uint64]bool{},
		newClusters: map[uint64]uint64{},
		tracks:      map[uint64]mkvTrack{},
		positions:   map[uint32]uint64{},
	}
	for _, c := range doc.children {
		if c.id == mkvCluster {
			st.oldClusters[uint64(c.start-doc.segStart)] = true
		}
	}
	return st
}

// scanTracks reads the track numbers, types and codecs before anything is
// written: attachments and video SEI depend on them, and Tracks may come after
// some of them in the file.
func (st *mkvState) scanTracks(doc *mkvDoc) error {
	for _, c := range doc.children {
		if c.id != mkvTracks {
			continue
		}
		entries, err := mkvChildren(st.j, c.body, 0)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.id != mkvTrackEntry {
				continue
			}
			t, err := mkvTrackSummary(st.j, e.body)
			if err != nil {
				return err
			}
			st.tracks[t.number] = t
			if isMKVSubtitleASS(t.codec) {
				st.hasASS = true
			}
		}
	}
	return nil
}

// mkvTrackSummary reads the number, type and codec of one TrackEntry.
func mkvTrackSummary(j *job, body []byte) (mkvTrack, error) {
	var t mkvTrack
	kids, err := mkvChildren(j, body, 0)
	if err != nil {
		return t, err
	}
	for _, k := range kids {
		switch k.id {
		case mkvTrackNumber:
			v, ok := ebmlUint(k.body)
			if !ok || v == 0 {
				return t, fmt.Errorf("%w: track number is zero or invalid", ErrMalformed)
			}
			t.number = v
		case mkvTrackType:
			t.typ, _ = ebmlUint(k.body)
		case mkvCodecID:
			t.codec = string(k.body)
		case mkvCodecPrivate:
			t.priv = k.body
		}
	}
	if t.number == 0 {
		return t, fmt.Errorf("%w: track has no number", ErrMalformed)
	}
	return t, nil
}

// isMKVSubtitleASS reports whether a codec ID is ASS or SSA subtitles, which
// need the fonts attached to the file to render.
func isMKVSubtitleASS(codec string) bool {
	switch codec {
	case "S_TEXT/ASS", "S_TEXT/SSA", "S_ASS", "S_SSA":
		return true
	}
	return false
}

// mkvFilter copies the children of body that the table allows, and reports
// the rest. It returns the new payload of the container, without its header.
func mkvFilter(j *job, body []byte, kids map[uint32]mkvNode, where string) ([]byte, error) {
	var out []byte
	for off := 0; off < len(body); {
		if err := j.tick(); err != nil {
			return nil, err
		}
		e, err := ebmlNext(body, off)
		if err != nil {
			return nil, err
		}
		off = e.end
		node, ok := kids[e.id]
		name := where + " " + mkvNodeName(node, e.id)
		if !ok {
			j.remove(KindUnknownBlock, where+fmt.Sprintf(" element %X", e.id), 1)
			continue
		}
		if node.drop {
			j.remove(node.kind, name, 1)
			continue
		}
		payload, err := mkvPayload(j, node, e.body, name)
		if err != nil {
			return nil, err
		}
		if node.keep && node.note != "" {
			j.keep(KindStructure, name+": "+node.note, 1)
		}
		out = appendEBML(out, e.id, payload)
	}
	return out, nil
}

// mkvNodeName returns the label of an element for the report.
func mkvNodeName(n mkvNode, id uint32) string {
	if n.name != "" {
		return n.name
	}
	return fmt.Sprintf("%X", id)
}

// mkvPayload computes the new payload of an allowed element.
func mkvPayload(j *job, n mkvNode, body []byte, where string) ([]byte, error) {
	switch {
	case n.special != nil:
		return n.special(j, body, where)
	case n.kids != nil:
		return mkvFilter(j, body, n.kids, where)
	}
	return body, nil
}

// trackEntry is the special handler of one TrackEntry. The table is built for
// this track's number and codec.
func (st *mkvState) trackEntry(j *job, body []byte, where string) ([]byte, error) {
	t, err := mkvTrackSummary(j, body)
	if err != nil {
		return nil, err
	}
	return mkvFilter(j, body, mkvTrackKids(t.number, t.codec), where)
}

// block is the special handler of every block. Audio and most video frames are
// copied unchanged. H.264 and H.265 frames have their SEI messages neutralised
// the same way as in MP4, which keeps every length. A laced video block is
// refused, because its frame boundaries are not checked here.
func (st *mkvState) block(j *job, body []byte, where string) ([]byte, error) {
	st.blocks++
	num, n, _, err := ebmlReadSize(body, 0)
	if err != nil {
		return nil, err
	}
	if len(body) < n+3 {
		return nil, fmt.Errorf("%w: block header runs past its element", ErrMalformed)
	}
	t, ok := st.tracks[num]
	if !ok {
		return nil, fmt.Errorf("%w: block refers to track %d, which has no TrackEntry", ErrMalformed, num)
	}
	c, lengthSize, err := mkvVideoNAL(t)
	if err != nil {
		return nil, err
	}
	if c == codecNone {
		if kind := mkvFrameKind(t); kind != "" {
			return mkvCleanFrameBlock(st.j, body, n, kind)
		}
		st.noteUninspectedFrames(t)
		return body, nil
	}
	if body[n+2]&0x06 != 0 {
		return nil, fmt.Errorf("%w: laced video block", ErrUnsupported)
	}
	out := append([]byte(nil), body...)
	frame := out[n+3:]
	if err := neutraliseSamples(st.j, frame, []uint64{uint64(len(frame))}, c, lengthSize); err != nil {
		return nil, err
	}
	return out, nil
}

// noteUninspectedFrames records, once per track, that the frames of a codec the
// cleaner does not parse are copied unchanged. Their in-stream metadata (AV1
// metadata OBUs, VP9 or MPEG-4 Part 2 user data) is not inspected.
func (st *mkvState) noteUninspectedFrames(t mkvTrack) {
	if t.typ != 1 || st.noted[t.number] {
		return
	}
	if st.noted == nil {
		st.noted = map[uint64]bool{}
	}
	st.noted[t.number] = true
	st.j.keep(KindStructure, fmt.Sprintf("Matroska video track %d (%s) frames copied; in-stream metadata not inspected", t.number, t.codec), 1)
}

// mkvFrameKind names the frame format of a video track whose frames the cleaner
// handles without NAL units: "jpeg" for Motion JPEG, "mpeg4" for MPEG-4 Part 2.
// VFW tracks name their format by the compression field of the
// BITMAPINFOHEADER in CodecPrivate. Other tracks return "".
func mkvFrameKind(t mkvTrack) string {
	if t.typ != 1 {
		return ""
	}
	codec := t.codec
	if codec == "V_MS/VFW/FOURCC" {
		if len(t.priv) < 20 {
			return ""
		}
		codec = upperASCII(string(t.priv[16:20]))
	}
	switch {
	case codec == "V_MJPEG" || aviIsJPEG(upperASCII(codec)):
		return "jpeg"
	case codec == "V_MPEG4/ISO/ASP" || aviIsMPEG4(upperASCII(codec)):
		return "mpeg4"
	}
	return ""
}

// mkvCleanFrameBlock cleans a block of a Motion JPEG or MPEG-4 track: the block
// header is kept and the frame is cleaned with the AVI frame rules. The frame
// can change size; the block's element size follows its body.
func mkvCleanFrameBlock(j *job, body []byte, n int, kind string) ([]byte, error) {
	if body[n+2]&0x06 != 0 {
		return nil, fmt.Errorf("%w: laced video block", ErrUnsupported)
	}
	frame := append([]byte(nil), body[n+3:]...)
	var out []byte
	var err error
	if kind == "jpeg" {
		out, err = cleanJPEGFrame(j, frame)
	} else {
		out = mpeg4StripUserData(j, frame)
	}
	if err != nil {
		return nil, err
	}
	return append(append([]byte(nil), body[:n+3]...), out...), nil
}

// mkvVideoNAL returns the NAL codec of a video track and the length of the NAL
// unit size fields, read from its CodecPrivate (avcC or hvcC).
func mkvVideoNAL(t mkvTrack) (nalCodec, int, error) {
	var c nalCodec
	var pos int
	switch t.codec {
	case "V_MPEG4/ISO/AVC":
		c, pos = codecH264, 4
	case "V_MPEGH/ISO/HEVC":
		c, pos = codecH265, 21
	default:
		return codecNone, 0, nil
	}
	if pos >= len(t.priv) {
		return codecNone, 0, fmt.Errorf("%w: video CodecPrivate is too short for its NAL length", ErrMalformed)
	}
	n := int(t.priv[pos]&3) + 1
	if n == 3 {
		return codecNone, 0, fmt.Errorf("%w: NAL length size of three bytes", ErrUnsupported)
	}
	return c, n, nil
}

// writeSegment builds the Segment content: SeekHead, then every kept child in
// its original order. Cues come where they were; SeekHead is rebuilt at the top.
func (st *mkvState) writeSegment(doc *mkvDoc) error {
	targets := []uint32{mkvInfo, mkvTracks}
	hasCues := false
	for _, c := range doc.children {
		if c.id == mkvCues {
			hasCues = true
		}
	}
	if hasCues {
		targets = append(targets, mkvCues)
	}
	for _, want := range targets[:2] {
		if !mkvHasChild(doc.children, want) {
			return fmt.Errorf("%w: Segment has no %X element", ErrMalformed, want)
		}
	}
	st.emitSeekHead(targets)
	for _, c := range doc.children {
		if err := st.writeChild(c); err != nil {
			return err
		}
	}
	return st.resolvePatches()
}

// mkvHasChild reports whether a child with the ID exists.
func mkvHasChild(children []ebmlElement, id uint32) bool {
	for _, c := range children {
		if c.id == id {
			return true
		}
	}
	return false
}

// writeChild writes one Segment child, or reports it as removed.
func (st *mkvState) writeChild(c ebmlElement) error {
	j := st.j
	switch c.id {
	case mkvInfo, mkvTracks:
		payload, err := st.filterChild(c)
		if err != nil {
			return err
		}
		st.emitAt(c.id, payload, nil)
	case mkvCluster:
		payload, err := mkvFilter(j, c.body, mkvClusterKids(st), "Matroska Cluster")
		if err != nil {
			return err
		}
		st.newClusters[uint64(c.start-st.segStart)] = uint64(len(st.body))
		st.emit(c.id, payload, nil)
	case mkvCues:
		return st.writeCues(c)
	case mkvAttachments:
		return st.writeAttachments(c)
	case mkvSeekHead:
		j.keep(KindStructure, "SeekHead rebuilt from the output positions", 1)
	case mkvTags:
		j.remove(KindTags, "Matroska Tags", 1)
	case mkvChapters:
		j.remove(KindTags, "Matroska Chapters", 1)
	case mkvVoid:
		j.remove(KindPadding, "Matroska Void", 1)
	case mkvCRC32:
		j.remove(KindPadding, "Matroska CRC-32", 1)
	default:
		j.remove(KindUnknownBlock, fmt.Sprintf("Matroska Segment element %X", c.id), 1)
	}
	return nil
}

// filterChild runs the table of a Segment child that has one (Info or Tracks).
func (st *mkvState) filterChild(c ebmlElement) ([]byte, error) {
	if c.id == mkvInfo {
		return mkvFilter(st.j, c.body, mkvInfoKids(), "Matroska Info")
	}
	return mkvFilter(st.j, c.body, mkvTracksKids(st), "Matroska Tracks")
}

// emitAt writes an element at the end of the body and records its output
// position for SeekHead.
func (st *mkvState) emitAt(id uint32, payload []byte, pats []mkvPatch) {
	if _, seen := st.positions[id]; !seen {
		st.positions[id] = uint64(len(st.body))
	}
	st.emit(id, payload, pats)
}

// emit appends an element. Patches inside payload are moved to their positions
// in the body. Sizes never depend on patch values, because every patched value
// is eight bytes.
func (st *mkvState) emit(id uint32, payload []byte, pats []mkvPatch) {
	hdr := append(ebmlIDBytes(id), ebmlVintBytes(uint64(len(payload)))...)
	shift := len(st.body) + len(hdr)
	st.body = append(st.body, hdr...)
	st.body = append(st.body, payload...)
	for _, p := range pats {
		p.at += shift
		st.patches = append(st.patches, p)
	}
}

// emitSeekHead writes SeekHead first. Its positions are patched at the end.
func (st *mkvState) emitSeekHead(targets []uint32) {
	var body []byte
	var pats []mkvPatch
	for _, t := range targets {
		var entry []byte
		var ep []mkvPatch
		entry, ep = appendChild(entry, ep, mkvSeekID, ebmlIDBytes(t), nil)
		entry, ep = appendChild(entry, ep, mkvSeekPosition, make([]byte, 8), []mkvPatch{{at: 0, seek: true, target: t}})
		body, pats = appendChild(body, pats, mkvSeek, entry, ep)
	}
	st.emit(mkvSeekHead, body, pats)
}

// appendChild appends an element to dst. The patches of the child are moved
// to their positions in dst, and the patches already in dst are returned too.
func appendChild(dst []byte, pats []mkvPatch, id uint32, body []byte, bp []mkvPatch) ([]byte, []mkvPatch) {
	hdr := append(ebmlIDBytes(id), ebmlVintBytes(uint64(len(body)))...)
	shift := len(dst) + len(hdr)
	dst = append(dst, hdr...)
	dst = append(dst, body...)
	for _, p := range bp {
		p.at += shift
		pats = append(pats, p)
	}
	return dst, pats
}

// resolvePatches fills in every seek position and cluster position.
func (st *mkvState) resolvePatches() error {
	for _, p := range st.patches {
		var v uint64
		var ok bool
		if p.seek {
			v, ok = st.positions[p.target]
		} else {
			v, ok = st.newClusters[p.old]
		}
		if !ok {
			return fmt.Errorf("%w: a reference points at no element", ErrMalformed)
		}
		binary.BigEndian.PutUint64(st.body[p.at:p.at+8], v)
	}
	return nil
}

// writeAttachments keeps the font attachments that ASS or SSA subtitles need,
// and removes every other attachment.
func (st *mkvState) writeAttachments(c ebmlElement) error {
	j := st.j
	children, err := mkvChildren(j, c.body, 0)
	if err != nil {
		return err
	}
	var payload []byte
	kept := 0
	for _, f := range children {
		if f.id != mkvAttachedFile {
			j.remove(KindUnknownBlock, "Matroska Attachments element", 1)
			continue
		}
		mime, err := mkvAttachedMIME(j, f.body)
		if err != nil {
			return err
		}
		if !st.hasASS || !isFontMIME(mime) {
			j.remove(KindAttachment, "Matroska attached file", 1)
			continue
		}
		sub, err := mkvFilter(j, f.body, mkvAttachedFileKids(), "Matroska attached font")
		if err != nil {
			return err
		}
		payload = appendEBML(payload, mkvAttachedFile, sub)
		kept++
	}
	if kept > 0 {
		j.keep(KindAttachment, "font attachments kept for ASS or SSA subtitles", kept)
		st.emitAt(c.id, payload, nil)
	}
	return nil
}

// mkvAttachedMIME returns the MIME type of an AttachedFile.
func mkvAttachedMIME(j *job, body []byte) (string, error) {
	kids, err := mkvChildren(j, body, 0)
	if err != nil {
		return "", err
	}
	for _, k := range kids {
		if k.id == 0x4660 {
			return string(k.body), nil
		}
	}
	return "", nil
}

// isFontMIME reports whether a MIME type is a font that subtitles can use.
func isFontMIME(mime string) bool {
	m := strings.ToLower(mime)
	return strings.HasPrefix(m, "font/") || strings.HasPrefix(m, "application/x-font") ||
		strings.HasPrefix(m, "application/x-truetype-font") || strings.HasPrefix(m, "application/vnd.ms-opentype") ||
		strings.HasPrefix(m, "application/font")
}

// mkvAttachedFileKids keeps the name, type, data and UID of an attachment and
// drops its description and usage times.
func mkvAttachedFileKids() map[uint32]mkvNode {
	return map[uint32]mkvNode{
		0x466E: mkvPlain("FileName"),
		0x4660: mkvPlain("FileMimeType"),
		0x465C: {name: "FileData", keep: true, note: "font data kept for subtitles"},
		0x46AE: mkvPlain("FileUID"),
		0x467E: mkvDropped("FileDescription", KindTags),
		0x4675: mkvDropped("FileReferral", KindProvenance),
		0x4661: mkvDropped("FileUsedStartTime", KindProvenance),
		0x4662: mkvDropped("FileUsedEndTime", KindProvenance),
	}
}
