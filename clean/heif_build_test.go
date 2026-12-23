package clean

import (
	"encoding/binary"
)

// The HEIF tests build their input by hand from the ISO base media layout, so
// the expected values never come from this package's own writer or parser.
// tFile describes one file; bytes lays it out as ftyp, meta, mdat and the
// optional extra top-level boxes.

// tItem is one item. method 0 puts data in the mdat, method 1 in the idat.
type tItem struct {
	id      uint32
	typ     string
	name    string
	hidden  bool
	method  uint8
	dataRef uint16
	data    []byte
	props   []tAssoc
	// contentType and contentEncoding are the strings after the name in an
	// infe of type mime or uri; they are written only when set.
	contentType     string
	contentEncoding string
}

// tAssoc links an item to a property by its 1-based index.
type tAssoc struct {
	prop      int
	essential bool
}

// tRef is one iref reference.
type tRef struct {
	typ  string
	from uint32
	to   []uint32
}

// tFile is one HEIF file to build.
type tFile struct {
	brand     string
	items     []tItem
	props     [][]byte
	refs      []tRef
	groups    [][]byte
	metaExtra [][]byte // raw boxes appended to meta after iprp
	topBefore [][]byte // raw top-level boxes before meta
	topAfter  [][]byte // raw top-level boxes after mdat
	mdatGap   []byte   // unreferenced bytes at the start of mdat
	idatExtra []byte   // unreferenced bytes at the start of idat
	hdlrName  string
	primary   uint32
	noMdat    bool
	ilocVer   uint8 // 0 unless set; 1 adds construction methods
	dinf      []byte
	pitmVer   uint8
	metaVer   uint8
	handler   string
	iloc      []byte // raw iloc override for hostile inputs
}

func tBox(typ string, payload []byte) []byte {
	return appendBox(nil, typ, payload)
}

func tFull(typ string, ver uint8, flags uint32, payload []byte) []byte {
	p := []byte{ver, byte(flags >> 16), byte(flags >> 8), byte(flags)}
	return tBox(typ, append(p, payload...))
}

func be16b(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
func be32b(v uint32) []byte {
	return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

// bytes lays out the file.
func (f tFile) bytes() []byte {
	brand := f.brand
	if brand == "" {
		brand = "heic"
	}
	handler := f.handler
	if handler == "" {
		handler = "pict"
	}
	var out []byte
	out = append(out, tBox("ftyp", append([]byte(brand+"\x00\x00\x00\x00mif1"), []byte("heic")...))...)
	for _, b := range f.topBefore {
		out = append(out, b...)
	}
	// Idat: unreferenced bytes first, then the method 1 items.
	var idat []byte
	idat = append(idat, f.idatExtra...)
	idatOff := map[uint32]int{}
	for _, it := range f.items {
		if it.method == 1 {
			idatOff[it.id] = len(idat)
			idat = append(idat, it.data...)
		}
	}
	var mdat []byte
	mdat = append(mdat, f.mdatGap...)
	mdatOff := map[uint32]int{}
	for _, it := range f.items {
		if it.method == 0 {
			mdatOff[it.id] = len(mdat)
			mdat = append(mdat, it.data...)
		}
	}
	// Two passes: the meta size does not depend on the offset values.
	meta := f.meta(map[uint32]uint32{}, idat, handler)
	base := uint32(len(out) + len(meta) + 8)
	offs := map[uint32]uint32{}
	for id, o := range mdatOff {
		offs[id] = base + uint32(o)
	}
	for id, o := range idatOff {
		offs[id] = uint32(o)
	}
	meta = f.meta(offs, idat, handler)
	out = append(out, meta...)
	if !f.noMdat {
		out = append(out, tBox("mdat", mdat)...)
	}
	for _, b := range f.topAfter {
		out = append(out, b...)
	}
	return out
}

// meta builds the meta box for the given item offsets.
func (f tFile) meta(offs map[uint32]uint32, idat []byte, handler string) []byte {
	var kids []byte
	var hdlr []byte
	hdlr = append(hdlr, 0, 0, 0, 0)
	hdlr = append(hdlr, handler...)
	hdlr = append(hdlr, make([]byte, 12)...)
	hdlr = append(hdlr, []byte(f.hdlrName)...)
	hdlr = append(hdlr, 0)
	kids = append(kids, tFull("hdlr", 0, 0, hdlr)...)
	if f.dinf != nil {
		kids = append(kids, f.dinf...)
	}
	primary := f.primary
	if primary == 0 && len(f.items) > 0 {
		primary = f.items[0].id
	}
	kids = append(kids, tFull("pitm", f.pitmVer, 0, be16b(int(primary)))...)
	if f.iloc != nil {
		kids = append(kids, f.iloc...)
	} else {
		kids = append(kids, f.ilocBox(offs)...)
	}
	kids = append(kids, f.iinfBox()...)
	if len(f.refs) > 0 {
		kids = append(kids, f.irefBox()...)
	}
	kids = append(kids, f.iprpBox()...)
	if f.hasIdat() {
		kids = append(kids, tBox("idat", idat)...)
	}
	for _, g := range f.groups {
		kids = append(kids, g...)
	}
	for _, b := range f.metaExtra {
		kids = append(kids, b...)
	}
	return tFull("meta", f.metaVer, 0, kids)
}

func (f tFile) hasIdat() bool {
	for _, it := range f.items {
		if it.method == 1 {
			return true
		}
	}
	return false
}

func (f tFile) ilocBox(offs map[uint32]uint32) []byte {
	ver := f.ilocVer
	if f.hasIdat() && ver == 0 {
		ver = 1
	}
	var b []byte
	b = append(b, 0x44, 0x00) // offset size 4, length size 4, base size 0, index size 0
	b = append(b, be16b(len(f.items))...)
	for _, it := range f.items {
		b = append(b, be16b(int(it.id))...)
		if ver >= 1 {
			b = append(b, be16b(int(it.method))...)
		}
		b = append(b, be16b(int(it.dataRef))...) // data reference index
		b = append(b, 0, 1)                      // one extent
		b = append(b, be32b(offs[it.id])...)
		b = append(b, be32b(uint32(len(it.data)))...)
	}
	return tFull("iloc", ver, 0, b)
}

func (f tFile) iinfBox() []byte {
	var b []byte
	b = append(b, be16b(len(f.items))...)
	for _, it := range f.items {
		var infe []byte
		infe = append(infe, be16b(int(it.id))...)
		infe = append(infe, 0, 0) // protection index
		infe = append(infe, it.typ...)
		infe = append(infe, []byte(it.name)...)
		infe = append(infe, 0)
		if it.contentType != "" || it.contentEncoding != "" {
			infe = append(infe, []byte(it.contentType)...)
			infe = append(infe, 0)
		}
		if it.contentEncoding != "" {
			infe = append(infe, []byte(it.contentEncoding)...)
			infe = append(infe, 0)
		}
		var flags uint32
		if it.hidden {
			flags = 1
		}
		b = append(b, tFull("infe", 2, flags, infe)...)
	}
	return tFull("iinf", 0, 0, b)
}

func (f tFile) irefBox() []byte {
	var b []byte
	for _, r := range f.refs {
		var body []byte
		body = append(body, be16b(int(r.from))...)
		body = append(body, be16b(len(r.to))...)
		for _, to := range r.to {
			body = append(body, be16b(int(to))...)
		}
		b = append(b, tBox(r.typ, body)...)
	}
	return tFull("iref", 0, 0, b)
}

func (f tFile) iprpBox() []byte {
	var ipco []byte
	for _, p := range f.props {
		ipco = append(ipco, p...)
	}
	var ipma []byte
	ipma = append(ipma, be32b(uint32(len(f.items)))...)
	for _, it := range f.items {
		ipma = append(ipma, be16b(int(it.id))...)
		ipma = append(ipma, byte(len(it.props)))
		for _, a := range it.props {
			v := byte(a.prop)
			if a.essential {
				v |= 0x80
			}
			ipma = append(ipma, v)
		}
	}
	var body []byte
	body = append(body, tBox("ipco", ipco)...)
	body = append(body, tFull("ipma", 0, 0, ipma)...)
	return tBox("iprp", body)
}

// Property builders. Each returns the whole box.

func tIspe(w, h uint32) []byte {
	return tFull("ispe", 0, 0, append(be32b(w), be32b(h)...))
}

func tNclx() []byte {
	body := []byte("nclx")
	body = append(body, 0, 1, 0, 1, 0, 6, 0x80)
	return tBox("colr", body)
}

func tHvcC(arrays ...[]byte) []byte {
	head := make([]byte, 22)
	head[0] = 1
	head[21] = 0xFC | 3 // NAL length size is 4 bytes
	body := append(head, byte(len(arrays)))
	for _, a := range arrays {
		body = append(body, a...)
	}
	return tBox("hvcC", body)
}

// hvcArray builds one NAL array with the given NAL units (each unit has no
// length prefix yet; this adds the 2-byte lengths).
func hvcArray(nalType byte, units ...[]byte) []byte {
	out := []byte{0x80 | nalType, 0, byte(len(units))}
	for _, u := range units {
		out = append(out, be16b(len(u))...)
		out = append(out, u...)
	}
	return out
}

// nal builds an HEVC NAL unit of the given type with a payload.
func nal(typ byte, payload ...[]byte) []byte {
	out := []byte{typ << 1, 0x01}
	for _, p := range payload {
		out = append(out, p...)
	}
	return out
}

// lenPrefixed joins NAL units with 4-byte length prefixes, as in an hvc1 item.
func lenPrefixed(units ...[]byte) []byte {
	var out []byte
	for _, u := range units {
		out = append(out, be32b(uint32(len(u)))...)
		out = append(out, u...)
	}
	return out
}

// seiMessage builds one SEI message: type and size with 0xFF coding.
func seiMessage(typ int, payload []byte) []byte {
	var out []byte
	t := typ
	for t >= 255 {
		out = append(out, 0xFF)
		t -= 255
	}
	out = append(out, byte(t))
	s := len(payload)
	for s >= 255 {
		out = append(out, 0xFF)
		s -= 255
	}
	out = append(out, byte(s))
	return append(out, payload...)
}

// seiNAL builds an SEI NAL unit (prefix type 39) from messages.
func seiNAL(msgs ...[]byte) []byte {
	var rbsp []byte
	for _, m := range msgs {
		rbsp = append(rbsp, m...)
	}
	rbsp = append(rbsp, 0x80)
	return append([]byte{39 << 1, 0x01}, rbsp...)
}

// av1OBU builds an AV1 OBU with a size field.
func av1OBU(typ byte, payload []byte) []byte {
	out := []byte{typ<<3 | 0x02}
	n := len(payload)
	for {
		b := byte(n & 0x7F)
		n >>= 7
		if n == 0 {
			out = append(out, b)
			break
		}
		out = append(out, b|0x80)
	}
	return append(out, payload...)
}

// exifItem builds an Exif item payload: a 4-byte TIFF offset, then a little
// endian TIFF whose IFD0 holds Make (tag 0x010F) and, when orient is not 0, the
// orientation (tag 0x0112), in tag order.
func exifItem(orient uint16, make string) []byte {
	entries := 1
	if orient != 0 {
		entries = 2
	}
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0}
	tiff = append(tiff, byte(entries), 0)
	valueOff := 8 + 2 + entries*12 + 4
	tiff = append(tiff, 0x0F, 0x01, 2, 0)
	tiff = append(tiff, byte(len(make)+1), 0, 0, 0)
	tiff = append(tiff, byte(valueOff), byte(valueOff>>8), 0, 0)
	if orient != 0 {
		tiff = append(tiff, 0x12, 0x01, 3, 0, 1, 0, 0, 0, byte(orient), 0, 0, 0)
	}
	tiff = append(tiff, 0, 0, 0, 0) // no next IFD
	tiff = append(tiff, []byte(make)...)
	tiff = append(tiff, 0)
	return append([]byte{0, 0, 0, 0}, tiff...)
}

// u32le reads a little endian uint32 (helper for tests).
func u32le(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
