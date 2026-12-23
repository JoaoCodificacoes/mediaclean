package clean

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"sort"
)

// This file builds TIFF files for the tests. The builder is separate from the
// cleaner: it writes what a test asks for, including hidden data in every place
// a TIFF can hold it. The tests check the cleaner's output against that
// description and against an independent decoder (golang.org/x/image/tiff).

// canary is the marker planted in every place hidden data can live. It must
// appear nowhere in the cleaned output.
const canary = "CANARY7731"

// Entry kinds. tifRaw writes raw bytes. tifBlobOff and tifBlobLen write the
// strip or tile offsets and byte counts of a page; tifChild writes pointers to
// other IFDs (SubIFDs, Exif, GPS).
const (
	tifRaw = iota
	tifBlobOff
	tifBlobLen
	tifChild
)

// tifEnt is one IFD entry to write.
type tifEnt struct {
	tag, typ uint16
	count    uint64
	raw      []byte
	kind     int
	blobs    []int
	kids     []*tifNode
}

// tifNode is one IFD and the link to the next IFD of its chain.
type tifNode struct {
	ents []tifEnt
	next *tifNode
	off  int
}

// tifSpec is a file to build.
type tifSpec struct {
	bigEndian bool
	bigTIFF   bool
	// pages is the top-level chain: IFD0, then the next pages.
	pages []tifPage
	// prefix is written after the header and before the first IFD. Nothing
	// references it.
	prefix []byte
	// gap is written between the IFD tables and the image data. Nothing
	// references it.
	gap []byte
	// trailing is written after the last image data block.
	trailing []byte
	// loop makes the last page of the chain point back to the first.
	loop bool
}

// tifPage describes one IFD of a chain.
type tifPage struct {
	w, h, spp, bps int
	compression    uint16
	photometric    uint16
	tiled          bool
	tw, th         int
	rps            int
	// blobs are the strips (or tiles) in order, as stored in the file.
	blobs [][]byte
	// slack is appended to the last blob. The decoder never reads it, but the
	// byte count of that blob includes it.
	slack []byte
	// newSubfileType, when set, writes NewSubfileType with this value.
	newSubfileType *uint32
	// extra entries are written as they are.
	extra []tifEnt
	// subs are SubIFD pages of this page.
	subs []tifPage
	// children are IFDs this page points to by tag, such as the Exif, GPS and
	// interoperability pointers.
	children []tifChildSpec
}

// tifChildSpec is a plain IFD that a page points to by one tag.
type tifChildSpec struct {
	tag  uint16
	ents []tifEnt
}

// tifBuilder writes one file.
type tifBuilder struct {
	bo    binary.AppendByteOrder
	big   bool
	nodes []*tifNode
	blobs [][]byte
	// blobOff is the file offset of each blob, set by build.
	blobOff []int
}

// tifFile builds a file from a spec.
func tifFile(spec tifSpec) []byte {
	b := &tifBuilder{bo: binary.LittleEndian, big: spec.bigTIFF}
	if spec.bigEndian {
		b.bo = binary.BigEndian
	}
	return b.build(spec)
}

// short, long and rational encode entries in the file's byte order.
func (b *tifBuilder) short(tag uint16, vals ...uint16) tifEnt {
	raw := make([]byte, 0, 2*len(vals))
	for _, v := range vals {
		raw = b.bo.AppendUint16(raw, v)
	}
	return tifEnt{tag: tag, typ: 3, count: uint64(len(vals)), raw: raw}
}

func (b *tifBuilder) long(tag uint16, vals ...uint32) tifEnt {
	raw := make([]byte, 0, 4*len(vals))
	for _, v := range vals {
		raw = b.bo.AppendUint32(raw, v)
	}
	return tifEnt{tag: tag, typ: 4, count: uint64(len(vals)), raw: raw}
}

func (b *tifBuilder) rational(tag uint16, num, den uint32) tifEnt {
	raw := b.bo.AppendUint32(b.bo.AppendUint32(nil, num), den)
	return tifEnt{tag: tag, typ: 5, count: 1, raw: raw}
}

// tifASCII returns an ASCII entry with a terminating NUL.
func tifASCII(tag uint16, s string) tifEnt {
	raw := append([]byte(s), 0)
	return tifEnt{tag: tag, typ: 2, count: uint64(len(raw)), raw: raw}
}

// tifBytes returns an entry of the given type. The raw bytes are padded to a
// whole number of values, and the count is the number of values.
func tifBytes(tag, typ uint16, raw []byte) tifEnt {
	size := tiffTypeSize(typ)
	for len(raw)%size != 0 {
		raw = append(raw, 0)
	}
	return tifEnt{tag: tag, typ: typ, count: uint64(len(raw) / size), raw: raw}
}

// pageNode turns a page into an IFD and registers its blobs.
func (b *tifBuilder) pageNode(p tifPage) *tifNode {
	n := &tifNode{}
	b.nodes = append(b.nodes, n)
	spp := p.spp
	if spp == 0 {
		spp = 1
	}
	bps := p.bps
	if bps == 0 {
		bps = 8
	}
	photo := p.photometric
	if photo == 0 {
		photo = 1
		if spp == 3 {
			photo = 2 // RGB
		}
	}
	bpsVals := make([]uint16, spp)
	for i := range bpsVals {
		bpsVals[i] = uint16(bps)
	}
	n.ents = append(n.ents,
		b.long(256, uint32(p.w)),
		b.long(257, uint32(p.h)),
		b.short(258, bpsVals...),
		b.short(259, p.compression),
		b.short(262, photo),
		b.short(277, uint16(spp)),
		b.short(284, 1),
		b.short(296, 2),
		b.rational(282, 72, 1),
		b.rational(283, 72, 1),
	)
	if p.newSubfileType != nil {
		n.ents = append(n.ents, b.long(254, *p.newSubfileType))
	}
	blobs := p.blobs
	if len(p.slack) > 0 && len(blobs) > 0 {
		last := append(append([]byte(nil), blobs[len(blobs)-1]...), p.slack...)
		blobs = append(append([][]byte(nil), blobs[:len(blobs)-1]...), last)
	}
	var idx []int
	for _, bl := range blobs {
		idx = append(idx, len(b.blobs))
		b.blobs = append(b.blobs, bl)
	}
	if p.tiled {
		n.ents = append(n.ents,
			b.long(322, uint32(p.tw)),
			b.long(323, uint32(p.th)),
			tifEnt{tag: 324, kind: tifBlobOff, blobs: idx},
			tifEnt{tag: 325, kind: tifBlobLen, blobs: idx},
		)
	} else {
		rps := p.rps
		if rps == 0 {
			rps = p.h
		}
		n.ents = append(n.ents,
			b.long(278, uint32(rps)),
			tifEnt{tag: 273, kind: tifBlobOff, blobs: idx},
			tifEnt{tag: 279, kind: tifBlobLen, blobs: idx},
		)
	}
	if len(p.subs) > 0 {
		var kids []*tifNode
		for _, s := range p.subs {
			kids = append(kids, b.pageNode(s))
		}
		n.ents = append(n.ents, tifEnt{tag: 330, kind: tifChild, kids: kids})
	}
	for _, c := range p.children {
		kid := &tifNode{ents: c.ents}
		b.nodes = append(b.nodes, kid)
		n.ents = append(n.ents, tifEnt{tag: c.tag, kind: tifChild, kids: []*tifNode{kid}})
	}
	n.ents = append(n.ents, p.extra...)
	sort.SliceStable(n.ents, func(i, j int) bool { return n.ents[i].tag < n.ents[j].tag })
	return n
}

// offSize is the size of an offset in this file.
func (b *tifBuilder) offSize() int {
	if b.big {
		return 8
	}
	return 4
}

// entSize is the size of one IFD entry.
func (b *tifBuilder) entSize() int {
	if b.big {
		return 20
	}
	return 12
}

// entTyp returns the TIFF type written for an entry.
func (b *tifBuilder) entTyp(en tifEnt) uint16 {
	switch en.kind {
	case tifBlobOff, tifBlobLen:
		if b.big {
			return 16
		}
		return 4
	case tifChild:
		if b.big {
			return 18
		}
		return 13
	}
	return en.typ
}

// entCount returns the number of values written for an entry.
func (b *tifBuilder) entCount(en tifEnt) uint64 {
	switch en.kind {
	case tifBlobOff, tifBlobLen:
		return uint64(len(en.blobs))
	case tifChild:
		return uint64(len(en.kids))
	}
	return en.count
}

// valueLen is the size in bytes of an entry's value.
func (b *tifBuilder) valueLen(en tifEnt) int {
	if en.kind == tifRaw {
		return len(en.raw)
	}
	return int(b.entCount(en)) * b.offSize()
}

// external reports whether an entry's value sits outside its IFD entry.
func (b *tifBuilder) external(en tifEnt) bool {
	return b.valueLen(en) > b.offSize()
}

// ifdTableSize is the size of an IFD table, counts and next pointer included.
func (b *tifBuilder) ifdTableSize(n *tifNode) int {
	countSize := 2
	if b.big {
		countSize = 8
	}
	return countSize + len(n.ents)*b.entSize() + b.offSize()
}

// layoutSize is the size of an IFD with its external values, which are written
// right after the table in entry order.
func (b *tifBuilder) layoutSize(n *tifNode) int {
	size := b.ifdTableSize(n)
	for _, en := range n.ents {
		if b.external(en) {
			size += pad2(b.valueLen(en))
		}
	}
	return size
}

// pad2 rounds n up to an even length: TIFF values start on a word boundary.
func pad2(n int) int { return n + n%2 }

// putOff appends an offset in the file's size.
func (b *tifBuilder) putOff(dst []byte, v uint64) []byte {
	if b.big {
		return b.bo.AppendUint64(dst, v)
	}
	return b.bo.AppendUint32(dst, uint32(v))
}

// valueBytes returns an entry's value. Offsets are read from blobOff and from
// the node offsets, which are set before this runs.
func (b *tifBuilder) valueBytes(en tifEnt) []byte {
	switch en.kind {
	case tifBlobOff:
		var out []byte
		for _, i := range en.blobs {
			out = b.putOff(out, uint64(b.blobOff[i]))
		}
		return out
	case tifBlobLen:
		var out []byte
		for _, i := range en.blobs {
			out = b.putOff(out, uint64(len(b.blobs[i])))
		}
		return out
	case tifChild:
		var out []byte
		for _, k := range en.kids {
			out = b.putOff(out, uint64(k.off))
		}
		return out
	}
	return en.raw
}

// build lays out the file and returns its bytes.
func (b *tifBuilder) build(spec tifSpec) []byte {
	var top []*tifNode
	for _, p := range spec.pages {
		top = append(top, b.pageNode(p))
	}
	for i := 0; i+1 < len(top); i++ {
		top[i].next = top[i+1]
	}
	if spec.loop && len(top) > 1 {
		top[len(top)-1].next = top[0]
	}
	hdr := 8
	if b.big {
		hdr = 16
	}
	pos := hdr + len(spec.prefix)
	for _, n := range b.nodes {
		n.off = pos
		pos += b.layoutSize(n)
	}
	pos += len(spec.gap)
	b.blobOff = make([]int, len(b.blobs))
	for i, bl := range b.blobs {
		b.blobOff[i] = pos
		pos += pad2(len(bl))
	}
	pos += len(spec.trailing)

	out := make([]byte, 0, pos)
	first := 0
	if len(top) > 0 {
		first = top[0].off
	}
	mark := []byte{'I', 'I'}
	if b.bo == binary.BigEndian {
		mark = []byte{'M', 'M'}
	}
	out = append(out, mark...)
	if b.big {
		out = b.bo.AppendUint16(out, 43)
		out = b.bo.AppendUint16(out, 8)
		out = b.bo.AppendUint16(out, 0)
		out = b.bo.AppendUint64(out, uint64(first))
	} else {
		out = b.bo.AppendUint16(out, 42)
		out = b.bo.AppendUint32(out, uint32(first))
	}
	out = append(out, spec.prefix...)
	for _, n := range b.nodes {
		if len(out) != n.off {
			panic("tiff builder: layout mismatch")
		}
		out = b.writeIFD(out, n)
	}
	out = append(out, spec.gap...)
	for _, bl := range b.blobs {
		out = append(out, bl...)
		if len(bl)%2 == 1 {
			out = append(out, 0)
		}
	}
	return append(out, spec.trailing...)
}

// writeIFD appends one IFD table, then its external values.
func (b *tifBuilder) writeIFD(out []byte, n *tifNode) []byte {
	if b.big {
		out = b.bo.AppendUint64(out, uint64(len(n.ents)))
	} else {
		out = b.bo.AppendUint16(out, uint16(len(n.ents)))
	}
	extPos := n.off + b.ifdTableSize(n)
	var exts [][]byte
	for _, en := range n.ents {
		out = b.bo.AppendUint16(out, en.tag)
		out = b.bo.AppendUint16(out, b.entTyp(en))
		if b.big {
			out = b.bo.AppendUint64(out, b.entCount(en))
		} else {
			out = b.bo.AppendUint32(out, uint32(b.entCount(en)))
		}
		val := b.valueBytes(en)
		if !b.external(en) {
			field := make([]byte, b.offSize())
			copy(field, val)
			out = append(out, field...)
			continue
		}
		out = b.putOff(out, uint64(extPos))
		exts = append(exts, val)
		extPos += pad2(len(val))
	}
	if n.next != nil {
		out = b.putOff(out, uint64(n.next.off))
	} else {
		out = b.putOff(out, 0)
	}
	for _, val := range exts {
		out = append(out, val...)
		if len(val)%2 == 1 {
			out = append(out, 0)
		}
	}
	return out
}

// tifEncoder returns a builder used only to encode entry values in the byte
// order and size of a file. Tests call it before they build the file.
func tifEncoder(bigEndian, bigTIFF bool) *tifBuilder {
	b := &tifBuilder{bo: binary.LittleEndian, big: bigTIFF}
	if bigEndian {
		b.bo = binary.BigEndian
	}
	return b
}

// tifPixels returns w*h pixels of spp samples, 8 bits each, in a pattern that
// changes in every row and column.
func tifPixels(w, h, spp int) []byte {
	out := make([]byte, 0, w*h*spp)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			for s := 0; s < spp; s++ {
				out = append(out, byte(x*7+y*13+s*31))
			}
		}
	}
	return out
}

// tifStrips splits pixel bytes into strips of rps rows.
func tifStrips(pix []byte, w, h, spp, rps int) [][]byte {
	row := w * spp
	var out [][]byte
	for y := 0; y < h; y += rps {
		end := y + rps
		if end > h {
			end = h
		}
		out = append(out, pix[y*row:end*row])
	}
	return out
}

// tifZlib compresses data as a zlib stream (TIFF compression 8).
func tifZlib(data []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return buf.Bytes()
}

// tifGray returns a one-page 8-bit grey image, uncompressed, four rows a strip.
func tifGray(bigEndian, bigTIFF bool, w, h int) []byte {
	pix := tifPixels(w, h, 1)
	return tifFile(tifSpec{bigEndian: bigEndian, bigTIFF: bigTIFF, pages: []tifPage{{
		w: w, h: h, spp: 1, bps: 8, compression: 1,
		blobs: tifStrips(pix, w, h, 1, 4),
		rps:   4,
	}}})
}

// hiddenTags returns entries that carry the canary in the fields a TIFF page
// can hold: personal, device, time, comment, vendor, geographic and private.
func hiddenTags() []tifEnt {
	c := canary
	return []tifEnt{
		tifASCII(269, "doc "+c),
		tifASCII(270, "desc "+c),
		tifASCII(271, "make "+c),
		tifASCII(272, "model "+c),
		tifASCII(285, "page "+c),
		tifASCII(305, "software "+c),
		tifASCII(306, "2001:02:03 04:05:06 "+c),
		tifASCII(315, "artist "+c),
		tifASCII(316, "host "+c),
		tifASCII(33432, "copyright "+c),
		tifBytes(700, 1, []byte("<x:xmpmeta>"+c+"</x:xmpmeta>")),
		tifBytes(33723, 7, []byte("iptc "+c)),
		tifBytes(34377, 7, []byte("8BIM "+c)),
		tifBytes(37724, 7, []byte("source "+c)),
		tifBytes(50341, 7, []byte("pim "+c)),
		tifASCII(32781, "image-id "+c),
		tifBytes(40091, 1, []byte("xp title "+c)),
		tifBytes(40092, 1, []byte("xp comment "+c)),
		tifBytes(40093, 1, []byte("xp author "+c)),
		tifBytes(40095, 1, []byte("xp subject "+c)),
		tifASCII(42112, "<GDALMetadata>"+c+"</GDALMetadata>"),
		tifASCII(34737, "GeoASCII "+c),
		tifASCII(60000, "unknown "+c),
		tifASCII(65000, "private "+c),
		tifASCII(42016, "unique "+c),
	}
}
