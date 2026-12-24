package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
)

// AVI is a RIFF file of type "AVI " (and, for OpenDML, "AVIX" continuation
// segments). The cleaner keeps an allow-list of chunks and rebuilds the file.
// Index structures hold file offsets (idx1 relative to the movi list or
// absolute, OpenDML indx and ix absolute), so every chunk's old and new
// position is recorded and the index fields are rewritten at the end. An index
// entry that points at a dropped chunk is malformed.
//
// Frames of H.264 and HEVC streams with SEI units, and MPEG-4 Part 2 frames
// with user data, are refused: their metadata is not removed yet.

const (
	aviPadding = "JUNK"
)

// aviChunk is one parsed chunk. For LIST and RIFF, kids and typ are set.
type aviChunk struct {
	pos  int // header position in the input
	end  int // end including the pad byte
	id   string
	size int // declared payload size
	typ  string
	kids []aviChunk
}

// aviParse reads the chunks in d[start:end]. Every chunk must fit.
func aviParse(j *job, d []byte, start, end int) ([]aviChunk, error) {
	var out []aviChunk
	for p := start; p < end; {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if end-p < 8 {
			return nil, fmt.Errorf("%w: AVI chunk header runs past its parent", ErrMalformed)
		}
		c := aviChunk{pos: p, id: string(d[p : p+4]), size: int(binary.LittleEndian.Uint32(d[p+4:]))}
		payload := p + 8
		if c.size > end-payload {
			return nil, fmt.Errorf("%w: AVI chunk %q runs past its parent", ErrMalformed, c.id)
		}
		c.end = payload + c.size + c.size&1
		if c.end > end {
			c.end = end // the pad byte of the last chunk may be missing
		}
		if c.id == "LIST" || c.id == "RIFF" {
			if c.size < 4 {
				return nil, fmt.Errorf("%w: AVI list without a type", ErrMalformed)
			}
			c.typ = string(d[payload : payload+4])
			kids, err := aviParse(j, d, payload+4, payload+c.size)
			if err != nil {
				return nil, err
			}
			c.kids = kids
		}
		out = append(out, c)
		p = c.end
	}
	return out, nil
}

// aviInterval maps an old byte range to its new start, or marks it removed.
type aviInterval struct {
	oldStart, oldEnd, newStart int
}

// aviFix is an index structure to rewrite once every position is known. pos
// is where its first field is in the output; the old values are read back from
// the output then, because they are copied unchanged until finish.
type aviFix struct {
	kind byte // 'i' idx1 entry, 'x' indx entry, 'c' ix chunk payload
	pos  int
}

// aviStream describes a stream from its strl list.
type aviStream struct {
	typ, codec string
	tag        uint16 // WAVEFORMATEX format tag of an audio stream
}

// aviWriter rebuilds the file.
type aviWriter struct {
	j         *job
	d         []byte
	out       []byte
	ivals     []aviInterval
	fixes     []aviFix
	streams   []aviStream
	firstMovi int            // old position of the first movi list, or -1
	cur       aviStream      // the stream whose strl list is being written
	frameNew  map[int]uint32 // new header position of a changed frame -> new size
	notes     map[string]int // findings tallied per file, reported at finish
}

// cleanAVI rewrites an AVI file.
func cleanAVI(j *job, data []byte) ([]byte, error) {
	top, trailing, err := aviTopLevel(j, data)
	if err != nil {
		return nil, err
	}
	w := &aviWriter{j: j, d: data, firstMovi: -1}
	for _, r := range top {
		if err := w.riff(r); err != nil {
			return nil, err
		}
	}
	if trailing > 0 {
		j.remove(KindTrailing, "bytes after the last RIFF chunk", trailing)
	}
	if err := w.finish(); err != nil {
		return nil, err
	}
	j.keep(KindStructure, "AVI frames, stream headers and index structure", len(w.ivals))
	return w.out, nil
}

// aviTopLevel parses the RIFF chunks at the start of the file. Bytes after the
// last RIFF chunk are trailing data. The first RIFF must be of type AVI.
func aviTopLevel(j *job, data []byte) ([]aviChunk, int, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "AVI " {
		return nil, 0, fmt.Errorf("%w: not an AVI file", ErrUnsupported)
	}
	var out []aviChunk
	p := 0
	for p+8 <= len(data) && string(data[p:p+4]) == "RIFF" {
		if err := j.tick(); err != nil {
			return nil, 0, err
		}
		size := int(binary.LittleEndian.Uint32(data[p+4:]))
		if p+8+size > len(data) {
			return nil, 0, fmt.Errorf("%w: RIFF chunk runs past the file", ErrMalformed)
		}
		kids, err := aviParse(j, data, p+12, p+8+size)
		if err != nil {
			return nil, 0, err
		}
		r := aviChunk{pos: p, end: p + 8 + size, id: "RIFF", size: size, typ: string(data[p+8 : p+12]), kids: kids}
		if r.typ != "AVI " && r.typ != "AVIX" {
			return nil, 0, fmt.Errorf("%w: RIFF of type %q", ErrUnsupported, r.typ)
		}
		out = append(out, r)
		p = r.end
	}
	return out, len(data) - p, nil
}

// skip drops a chunk and records its range as removed.
func (w *aviWriter) skip(c aviChunk, kind Kind, location string, n int) {
	w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: -1})
	w.j.remove(kind, location, n)
}

// keepRange copies the bytes of a chunk, with its header, and records it.
func (w *aviWriter) keepRange(c aviChunk) {
	w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: len(w.out)})
	w.out = append(w.out, w.d[c.pos:c.pos+8+c.size]...)
	if c.size&1 == 1 {
		w.out = append(w.out, 0) // the pad byte is written as zero, not copied
	}
}

// putHeader writes a chunk with a new payload, in place of the input chunk c.
func (w *aviWriter) putHeader(c aviChunk, payload []byte) {
	w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: len(w.out)})
	w.out = append(w.out, c.id...)
	w.out = binary.LittleEndian.AppendUint32(w.out, uint32(len(payload)))
	w.out = append(w.out, payload...)
	if len(payload)&1 == 1 {
		w.out = append(w.out, 0)
	}
}

// frameChunk writes one stream data chunk after its codec's cleaning. A chunk of
// a stream that has no strl list is malformed.
func (w *aviWriter) frameChunk(c aviChunk) error {
	n := aviStreamNumber(c.id)
	if n >= len(w.streams) {
		return fmt.Errorf("%w: AVI data chunk %q has no stream list", ErrMalformed, c.id)
	}
	payload := w.d[c.pos+8 : c.pos+8+c.size]
	out, err := w.aviTransformFrame(c.id, w.streams[n], payload)
	if err != nil {
		return err
	}
	pos := len(w.out)
	w.putHeader(c, out)
	if len(out) != c.size {
		if w.frameNew == nil {
			w.frameNew = map[int]uint32{}
		}
		w.frameNew[pos] = uint32(len(out))
	}
	return nil
}

// begin starts a chunk or list in the output and returns its header position.
func (w *aviWriter) begin(id string) int {
	pos := len(w.out)
	w.out = append(w.out, id...)
	w.out = binary.LittleEndian.AppendUint32(w.out, 0)
	return pos
}

// end patches the size of a chunk begun at pos and adds the pad byte.
func (w *aviWriter) end(pos int) {
	size := len(w.out) - pos - 8
	binary.LittleEndian.PutUint32(w.out[pos+4:], uint32(size))
	if size&1 == 1 {
		w.out = append(w.out, 0)
	}
}

// riff writes one RIFF chunk: AVI, or AVIX (an OpenDML continuation).
func (w *aviWriter) riff(r aviChunk) error {
	w.ivals = append(w.ivals, aviInterval{oldStart: r.pos, oldEnd: r.end, newStart: len(w.out)})
	pos := w.begin("RIFF")
	w.out = append(w.out, r.typ...)
	for _, c := range r.kids {
		if err := w.topChild(c); err != nil {
			return err
		}
	}
	binary.LittleEndian.PutUint32(w.out[pos+4:], uint32(len(w.out)-pos-8))
	return nil
}

// topChild handles a chunk directly inside a RIFF chunk.
func (w *aviWriter) topChild(c aviChunk) error {
	switch {
	case c.id == "LIST" && c.typ == "hdrl":
		return w.list(c, w.hdrlChild)
	case c.id == "LIST" && c.typ == "INFO":
		// Text tags of the file, removed as a whole; each child is reported.
		w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: -1})
		for _, k := range c.kids {
			w.j.remove(KindComment, "AVI INFO "+k.id, 1)
		}
	case c.id == "LIST" && c.typ == "movi":
		if w.firstMovi < 0 {
			w.firstMovi = c.pos
		}
		return w.list(c, w.moviChild)
	case c.id == "idx1":
		return w.idx1(c)
	case len(c.id) == 4 && c.id[:2] == "ix":
		return w.ix(c)
	case c.id == aviPadding:
		w.skip(c, KindPadding, "AVI JUNK chunk", 1)
	case c.id == "IDIT" || c.id == "ISMP":
		w.skip(c, KindDates, "AVI "+c.id+" chunk", 1)
	case c.id == "ID3 ":
		w.skip(c, KindTags, "AVI ID3 chunk", 1)
	default:
		w.skip(c, KindUnknownBlock, "AVI top-level chunk "+c.id, 1)
	}
	return nil
}

// list writes a LIST chunk whose children are handled by child.
func (w *aviWriter) list(c aviChunk, child func(aviChunk) error) error {
	w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: len(w.out)})
	pos := w.begin("LIST")
	w.out = append(w.out, c.typ...)
	for _, k := range c.kids {
		if err := child(k); err != nil {
			return err
		}
	}
	binary.LittleEndian.PutUint32(w.out[pos+4:], uint32(len(w.out)-pos-8))
	return nil
}

// hdrlChild handles a chunk inside the header list.
func (w *aviWriter) hdrlChild(c aviChunk) error {
	switch {
	case c.id == "avih":
		w.aviAvih(c)
	case c.id == "LIST" && c.typ == "strl":
		st := w.aviStreamInfo(c.kids)
		w.streams = append(w.streams, st)
		w.cur = st
		return w.list(c, w.strlChild)
	case c.id == "LIST" && c.typ == "odml":
		return w.list(c, func(k aviChunk) error {
			if k.id == "dmlh" {
				w.keepRange(k)
				return nil
			}
			w.skip(k, KindUnknownBlock, "AVI OpenDML list chunk "+k.id, 1)
			return nil
		})
	case c.id == "LIST" && c.typ == "INFO":
		// The whole list is removed; its children are reported one by one.
		w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: -1})
		for _, k := range c.kids {
			w.j.remove(KindComment, "AVI INFO "+k.id, 1)
		}
	case c.id == aviPadding:
		w.skip(c, KindPadding, "AVI JUNK chunk", 1)
	default:
		w.skip(c, KindUnknownBlock, "AVI header chunk "+c.id, 1)
	}
	return nil
}

// strlChild handles a chunk inside a stream list.
func (w *aviWriter) strlChild(c aviChunk) error {
	switch c.id {
	case "strh":
		return w.aviStrh(c)
	case "strf":
		return w.aviStrf(c)
	case "indx":
		w.indx(c)
	case "strn":
		w.skip(c, KindComment, "AVI stream name", 1)
	case "strd":
		w.skip(c, KindUnknownBlock, "AVI stream driver data", 1)
	case aviPadding:
		w.skip(c, KindPadding, "AVI JUNK chunk", 1)
	default:
		w.skip(c, KindUnknownBlock, "AVI stream chunk "+c.id, 1)
	}
	return nil
}

// aviStreamInfo reads a stream's type and codec from its strh and strf chunks.
func (w *aviWriter) aviStreamInfo(kids []aviChunk) aviStream {
	var s aviStream
	for _, k := range kids {
		p := w.d[k.pos+8 : k.pos+8+k.size]
		switch k.id {
		case "strh":
			if len(p) >= 8 {
				s.typ = string(p[0:4])
				if s.typ == "vids" {
					s.codec = string(p[4:8])
				}
			}
		case "strf":
			if s.typ == "vids" && len(p) >= 20 {
				s.codec = string(p[16:20])
			}
			if s.typ == "auds" && len(p) >= 2 {
				s.tag = binary.LittleEndian.Uint16(p[0:2])
			}
		}
	}
	return s
}

// moviChild handles a chunk inside a movi list (or a rec list in it).
func (w *aviWriter) moviChild(c aviChunk) error {
	switch {
	case c.id == "LIST" && c.typ == "rec ":
		return w.list(c, w.moviChild)
	case aviIsFrameID(c.id):
		if err := w.frameChunk(c); err != nil {
			return err
		}
	case len(c.id) == 4 && c.id[:2] == "ix":
		return w.ix(c)
	case c.id == "IDIT" || c.id == "ISMP":
		w.skip(c, KindDates, "AVI "+c.id+" chunk in movi", 1)
	case c.id == aviPadding:
		// Zero-filled padding is kept: index entries may point into it, and it
		// holds no data. Padding with other bytes is dropped, and an index that
		// points into it is then refused by finish.
		if aviAllZero(w.d[c.pos+8 : c.pos+8+c.size]) {
			w.keepRange(c)
			w.j.keep(KindPadding, "zero-filled AVI JUNK chunk in movi kept for index offsets", 1)
			return nil
		}
		w.skip(c, KindPadding, "AVI JUNK chunk in movi", 1)
	default:
		return fmt.Errorf("%w: AVI movi chunk %q is not a frame", ErrUnsupported, c.id)
	}
	return nil
}

// aviIsFrameID reports whether an id is a stream data chunk: two stream digits
// and dc, db, wb or pc.
func aviAllZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func aviIsFrameID(id string) bool {
	if len(id) != 4 || id[0] < '0' || id[0] > '9' || id[1] < '0' || id[1] > '9' {
		return false
	}
	switch id[2:] {
	case "dc", "db", "wb", "pc":
		return true
	}
	return false
}

// aviStreamNumber returns the stream an id belongs to.
func aviStreamNumber(id string) int {
	return int(id[0]-'0')*10 + int(id[1]-'0')
}

func upperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

func aviIsMPEG4(c string) bool {
	switch c {
	case "XVID", "DIVX", "DX50", "MP4V", "FMP4", "3IVX", "3IV2", "MP42", "M4S2", "MP4S":
		return true
	}
	return false
}

func aviIsH264(c string) bool {
	switch c {
	case "H264", "X264", "AVC1", "DAVC":
		return true
	}
	return false
}

func aviIsHEVC(c string) bool {
	switch c {
	case "HEVC", "HVC1", "H265", "X265":
		return true
	}
	return false
}

func bytesContain(b, sub []byte) bool {
	return bytes.Contains(b, sub)
}

// annexBHasNAL reports whether an Annex B frame has a NAL unit whose header
// byte match accepts. Frames stored length-prefixed are not searched for start
// codes, so this check depends on the Annex B layout that AVI files use.
func annexBHasNAL(b []byte, match func(byte) bool) bool {
	for i := 0; i+3 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 && match(b[i+3]) {
			return true
		}
	}
	return false
}

// idx1 copies the legacy index and records its entries for rewriting.
func (w *aviWriter) idx1(c aviChunk) error {
	w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: len(w.out)})
	pos := w.begin("idx1")
	if c.size%16 != 0 {
		// Some muxers leave a partial entry at the end. It names no chunk, so it
		// is dropped and reported; the whole entries are kept.
		w.j.remove(KindTrailing, "partial entry at the end of the AVI index", c.size%16)
	}
	for k := 0; k < c.size/16; k++ {
		w.fixes = append(w.fixes, aviFix{kind: 'i', pos: len(w.out)})
		w.out = append(w.out, w.d[c.pos+8+16*k:c.pos+8+16*k+16]...)
	}
	w.end(pos)
	return nil
}

// indx copies an OpenDML index of indexes (type 0) and records its entries.
// Any other index type in a stream list is kept as it is; it holds no offsets
// the cleaner rewrites, so its entries are checked by finish when they are used.
func (w *aviWriter) indx(c aviChunk) {
	p := w.d[c.pos+8 : c.pos+8+c.size]
	n := 0
	if len(p) >= 24 {
		n = int(binary.LittleEndian.Uint32(p[4:]))
	}
	if len(p) < 24 || p[3] != 0 || 24+16*n > len(p) {
		w.keepRange(c)
		return
	}
	w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: len(w.out)})
	pos := w.begin("indx")
	w.out = append(w.out, p[:24]...)
	for k := 0; k < n; k++ {
		w.fixes = append(w.fixes, aviFix{kind: 'x', pos: len(w.out)})
		w.out = append(w.out, p[24+16*k:24+16*k+16]...)
	}
	w.end(pos)
}

// ix copies a standard OpenDML index and records its base and entries.
func (w *aviWriter) ix(c aviChunk) error {
	p := w.d[c.pos+8 : c.pos+8+c.size]
	if len(p) < 24 || p[3] != 1 {
		return fmt.Errorf("%w: unsupported AVI index type", ErrUnsupported)
	}
	n := int(binary.LittleEndian.Uint32(p[4:]))
	if 24+8*n > len(p) {
		return fmt.Errorf("%w: AVI index runs past its chunk", ErrMalformed)
	}
	w.ivals = append(w.ivals, aviInterval{oldStart: c.pos, oldEnd: c.end, newStart: len(w.out)})
	pos := w.begin(c.id)
	w.fixes = append(w.fixes, aviFix{kind: 'c', pos: len(w.out)})
	w.out = append(w.out, p[:24+8*n]...)
	w.end(pos)
	return nil
}

// newPos maps an old file offset to its new offset. Offsets inside a dropped
// chunk have no new position; an index that points there is malformed.
func (w *aviWriter) newPos(old int) (int, error) {
	k := sort.Search(len(w.ivals), func(i int) bool { return w.ivals[i].oldStart > old }) - 1
	if k < 0 || old >= w.ivals[k].oldEnd || w.ivals[k].newStart < 0 {
		return 0, fmt.Errorf("%w: AVI index points at data that was dropped", ErrMalformed)
	}
	return w.ivals[k].newStart + old - w.ivals[k].oldStart, nil
}

// finish rewrites every index field to the new offsets.
func (w *aviWriter) finish() error {
	if err := w.finishIdx1(); err != nil {
		return err
	}
	w.flushNotes()
	for _, f := range w.fixes {
		switch f.kind {
		case 'x':
			old := int(binary.LittleEndian.Uint64(w.out[f.pos:]))
			n, err := w.newPos(old)
			if err != nil {
				return err
			}
			binary.LittleEndian.PutUint64(w.out[f.pos:], uint64(n))
		case 'c':
			base := int(binary.LittleEndian.Uint64(w.out[f.pos+12:]))
			newBase, err := w.newPos(base)
			if err != nil {
				return err
			}
			binary.LittleEndian.PutUint64(w.out[f.pos+12:], uint64(newBase))
			n := int(binary.LittleEndian.Uint32(w.out[f.pos+4:]))
			for k := 0; k < n; k++ {
				e := f.pos + 24 + 8*k
				abs, err := w.newPos(base + int(binary.LittleEndian.Uint32(w.out[e:])))
				if err != nil {
					return err
				}
				binary.LittleEndian.PutUint32(w.out[e:], uint32(abs-newBase))
				if size, ok := w.frameNew[abs-8]; ok {
					// The size keeps the non-keyframe flag in its top bit.
					flag := binary.LittleEndian.Uint32(w.out[e+4:]) & 0x80000000
					binary.LittleEndian.PutUint32(w.out[e+4:], size|flag)
				}
			}
		}
	}
	return nil
}

// aviNamesChunk reports whether the bytes at off hold the chunk an idx1 entry
// names. A "rec " entry points at the LIST header of that record list, and a
// "7Fxx" entry (written by some OpenDML muxers) points at an ix index chunk.
func (w *aviWriter) aviNamesChunk(d []byte, off int, cid string) bool {
	if off < 0 || off+4 > len(d) {
		return false
	}
	got := string(d[off : off+4])
	switch {
	case got == cid:
		return true
	case cid == "rec " && got == "LIST":
		return true
	case cid == "7Fxx" && got[:2] == "ix":
		return true
	}
	return false
}

// finishIdx1 rewrites the legacy index. Entry offsets are absolute file offsets
// or relative to the "movi" fourcc (the movi list header plus 8). Some files mix
// the two, so each entry is resolved on its own: the reading whose target holds
// the named chunk wins, and when both do, the file's usual convention decides.
func (w *aviWriter) finishIdx1() error {
	var idx []aviFix
	for _, f := range w.fixes {
		if f.kind == 'i' {
			idx = append(idx, f)
		}
	}
	if len(idx) == 0 {
		return nil
	}
	if w.firstMovi < 0 {
		return fmt.Errorf("%w: idx1 without a movi list", ErrMalformed)
	}
	movi := w.firstMovi + 8
	base, err := w.newPos(movi)
	if err != nil {
		return err
	}
	relativeDefault := w.idx1Relative(idx)
	for _, f := range idx {
		cid := string(w.out[f.pos : f.pos+4])
		old := int(binary.LittleEndian.Uint32(w.out[f.pos+8:]))
		if cid == "7Fxx" && old == 0 {
			continue // an unused index slot: offset 0 names nothing and stays
		}
		absOK := w.aviNamesChunk(w.d, old, cid)
		relOK := w.aviNamesChunk(w.d, movi+old, cid)
		relative := relativeDefault
		switch {
		case absOK && !relOK:
			relative = false
		case relOK && !absOK:
			relative = true
		case !absOK && !relOK:
			return fmt.Errorf("%w: idx1 entry %q names no chunk", ErrMalformed, cid)
		}
		target := old
		if relative {
			target = movi + old
		}
		abs, err := w.newPos(target)
		if err != nil {
			return err
		}
		if !w.aviNamesChunk(w.out, abs, cid) {
			return fmt.Errorf("%w: rewritten idx1 entry names no %q chunk", ErrMalformed, cid)
		}
		val := abs
		if relative {
			val = abs - base
		}
		binary.LittleEndian.PutUint32(w.out[f.pos+8:], uint32(val))
		if size, ok := w.frameNew[abs]; ok {
			binary.LittleEndian.PutUint32(w.out[f.pos+12:], size)
		}
	}
	return nil
}

// idx1Relative reports whether the file's idx1 offsets are relative to movi,
// judged by the entries that only one reading explains. It defaults to absolute.
func (w *aviWriter) idx1Relative(idx []aviFix) bool {
	movi := w.firstMovi + 8
	votes := 0
	for _, f := range idx {
		cid := string(w.out[f.pos : f.pos+4])
		old := int(binary.LittleEndian.Uint32(w.out[f.pos+8:]))
		absOK := w.aviNamesChunk(w.d, old, cid)
		relOK := w.aviNamesChunk(w.d, movi+old, cid)
		switch {
		case relOK && !absOK:
			votes++
		case absOK && !relOK:
			votes--
		}
	}
	return votes > 0
}
