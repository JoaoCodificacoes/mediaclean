package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// hreader reads big-endian fields from one bounded range of a file. Every read
// checks the range first, so a field that runs past its box is malformed, never
// a panic.
type hreader struct {
	b   []byte
	pos int
	end int
}

func newHReader(b []byte, start, end int) *hreader {
	return &hreader{b: b, pos: start, end: end}
}

// left returns the number of unread bytes in the range.
func (r *hreader) left() int { return r.end - r.pos }

// take returns the next n bytes and advances past them.
func (r *hreader) take(n int) ([]byte, error) {
	if n < 0 || r.left() < n {
		return nil, fmt.Errorf("%w: field runs past its box", ErrMalformed)
	}
	out := r.b[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *hreader) u8() (uint8, error) {
	b, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (r *hreader) u16() (uint16, error) {
	b, err := r.take(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b), nil
}

func (r *hreader) u32() (uint32, error) {
	b, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b), nil
}

// uN reads an unsigned field of n bytes. The ISO base media file format only
// allows 0, 4 and 8 for the sized fields of iloc.
func (r *hreader) uN(n int) (uint64, error) {
	switch n {
	case 0:
		return 0, nil
	case 4:
		v, err := r.u32()
		return uint64(v), err
	case 8:
		b, err := r.take(8)
		if err != nil {
			return 0, err
		}
		return binary.BigEndian.Uint64(b), nil
	}
	return 0, fmt.Errorf("%w: unsupported field size %d", ErrMalformed, n)
}

// fourcc reads a four-character code.
func (r *hreader) fourcc() (string, error) {
	b, err := r.take(4)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// cstring reads a null-terminated string inside the range.
func (r *hreader) cstring() (string, error) {
	i := bytes.IndexByte(r.b[r.pos:r.end], 0)
	if i < 0 {
		return "", fmt.Errorf("%w: string is not terminated", ErrMalformed)
	}
	s := string(r.b[r.pos : r.pos+i])
	r.pos += i + 1
	return s, nil
}

// fullBox reads the version and the 24-bit flags of a FullBox.
func (r *hreader) fullBox() (uint8, uint32, error) {
	v, err := r.u8()
	if err != nil {
		return 0, 0, err
	}
	f, err := r.take(3)
	if err != nil {
		return 0, 0, err
	}
	return v, uint32(f[0])<<16 | uint32(f[1])<<8 | uint32(f[2]), nil
}

// heifExtent is one byte range of an item. off is absolute in the file for
// construction method 0, and relative to the idat box for method 1.
type heifExtent struct {
	off, length uint64
}

// heifAssoc links an item to one property. prop is the 1-based property index.
type heifAssoc struct {
	prop      int
	essential bool
}

// heifItem is one entry of the meta box: its id, four-character type, the data
// layout from iloc and the property links from ipma.
type heifItem struct {
	id      uint32
	typ     string
	name    string
	infeVer uint8
	hidden  bool
	hasInfe bool
	method  uint8
	dataRef uint16
	hasLoc  bool
	extents []heifExtent
	assoc   []heifAssoc
}

// heifRef is one reference from an item to other items (iref).
type heifRef struct {
	typ  string
	from uint32
	to   []uint32
}

// heifGroup is one entity group (grpl).
type heifGroup struct {
	typ     string
	id      uint32
	members []uint32
}

// heifProp is one property box of ipco, the whole box including its header.
type heifProp struct {
	typ string
	raw []byte
}

// heifMeta is the parsed meta box. Items keep the order of iinf.
type heifMeta struct {
	primary     uint32
	handlerName string
	dinf        []byte
	items       []*heifItem
	byID        map[uint32]*heifItem
	refs        []heifRef
	props       []heifProp
	groups      []heifGroup
	idat        []byte
	hasIdat     bool
}

// parseHEIFMeta reads the meta box. Children it does not know are dropped and
// listed in the report, never kept. Structure it cannot read is refused.
func parseHEIFMeta(j *job, data []byte, meta isoBox) (*heifMeta, error) {
	r := newHReader(data, meta.start+meta.hdr, meta.end)
	ver, _, err := r.fullBox()
	if err != nil {
		return nil, err
	}
	if ver != 0 {
		return nil, fmt.Errorf("%w: meta box version %d", ErrUnsupported, ver)
	}
	kids, err := parseBoxes(j, data, r.pos, meta.end, 1)
	if err != nil {
		return nil, err
	}
	m := &heifMeta{byID: map[uint32]*heifItem{}}
	var iloc, iinf, iprp *isoBox
	for i := range kids {
		k := kids[i]
		switch k.typ {
		case "hdlr":
			if err := parseHEIFHdlr(m, data, k); err != nil {
				return nil, err
			}
		case "pitm":
			if err := parseHEIFPitm(m, data, k); err != nil {
				return nil, err
			}
		case "iloc":
			iloc = &kids[i]
		case "iinf":
			iinf = &kids[i]
		case "iref":
			if err := parseHEIFIref(j, m, data, k); err != nil {
				return nil, err
			}
		case "iprp":
			iprp = &kids[i]
		case "idat":
			if m.hasIdat {
				return nil, fmt.Errorf("%w: more than one idat box", ErrMalformed)
			}
			m.idat = data[k.start+k.hdr : k.end]
			m.hasIdat = true
		case "grpl":
			if err := parseHEIFGrpl(j, m, data, k); err != nil {
				return nil, err
			}
		case "dinf":
			if err := checkHEIFDinf(j, data, k); err != nil {
				return nil, err
			}
			m.dinf = data[k.start:k.end]
		default:
			j.remove(KindStructure, "meta child "+k.typ, 1)
		}
	}
	if iinf != nil {
		if err := parseHEIFIinf(j, m, data, *iinf); err != nil {
			return nil, err
		}
	}
	if iloc != nil {
		if err := parseHEIFIloc(j, m, data, *iloc); err != nil {
			return nil, err
		}
	}
	if iprp != nil {
		if err := parseHEIFIprp(j, m, data, *iprp); err != nil {
			return nil, err
		}
	}
	if m.primary == 0 {
		return nil, fmt.Errorf("%w: no primary item", ErrMalformed)
	}
	if _, ok := m.byID[m.primary]; !ok {
		return nil, fmt.Errorf("%w: primary item is not in iinf", ErrMalformed)
	}
	return m, nil
}

// parseHEIFHdlr checks that the handler is the picture handler. Its name is a
// free text field, so it is dropped and listed when it holds a value.
func parseHEIFHdlr(m *heifMeta, data []byte, b isoBox) error {
	r := newHReader(data, b.start+b.hdr, b.end)
	if _, _, err := r.fullBox(); err != nil {
		return err
	}
	if _, err := r.u32(); err != nil { // pre_defined
		return err
	}
	typ, err := r.fourcc()
	if err != nil {
		return err
	}
	if typ != "pict" {
		return fmt.Errorf("%w: handler %q is not pict", ErrUnsupported, typ)
	}
	if _, err := r.take(12); err != nil {
		return err
	}
	name, err := r.cstring()
	if err != nil {
		return err
	}
	m.handlerName = name
	return nil
}

func parseHEIFPitm(m *heifMeta, data []byte, b isoBox) error {
	r := newHReader(data, b.start+b.hdr, b.end)
	ver, _, err := r.fullBox()
	if err != nil {
		return err
	}
	if ver == 0 {
		v, err := r.u16()
		m.primary = uint32(v)
		return err
	}
	v, err := r.u32()
	m.primary = v
	return err
}

// parseHEIFIinf reads the item information entries. Each entry gives the item
// id, its four-character type and whether it is hidden.
func parseHEIFIinf(j *job, m *heifMeta, data []byte, b isoBox) error {
	r := newHReader(data, b.start+b.hdr, b.end)
	ver, _, err := r.fullBox()
	if err != nil {
		return err
	}
	count := 2
	if ver != 0 {
		count = 4
	}
	if _, err := r.take(count); err != nil {
		return err
	}
	kids, err := parseBoxes(j, data, r.pos, b.end, 1)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if k.typ != "infe" {
			j.remove(KindStructure, "iinf child "+k.typ, 1)
			continue
		}
		it, err := parseHEIFInfe(data, k)
		if err != nil {
			return err
		}
		if _, dup := m.byID[it.id]; dup {
			return fmt.Errorf("%w: item %d listed twice", ErrMalformed, it.id)
		}
		m.items = append(m.items, it)
		m.byID[it.id] = it
	}
	return nil
}

func parseHEIFInfe(data []byte, b isoBox) (*heifItem, error) {
	r := newHReader(data, b.start+b.hdr, b.end)
	ver, flags, err := r.fullBox()
	if err != nil {
		return nil, err
	}
	it := &heifItem{infeVer: ver, hidden: flags&1 != 0, hasInfe: true}
	switch ver {
	case 0, 1:
		v, err := r.u16()
		if err != nil {
			return nil, err
		}
		it.id = uint32(v)
		if _, err := r.u16(); err != nil { // protection index
			return nil, err
		}
		it.name, err = r.cstring()
		return it, err
	case 2, 3:
		if ver == 2 {
			v, err := r.u16()
			if err != nil {
				return nil, err
			}
			it.id = uint32(v)
		} else {
			v, err := r.u32()
			if err != nil {
				return nil, err
			}
			it.id = v
		}
		if _, err := r.u16(); err != nil { // protection index
			return nil, err
		}
		it.typ, err = r.fourcc()
		if err != nil {
			return nil, err
		}
		it.name, err = r.cstring()
		return it, err
	}
	return nil, fmt.Errorf("%w: infe version %d", ErrUnsupported, ver)
}

// parseHEIFIloc reads where each item's bytes are. Construction methods 0
// (file) and 1 (idat) are read; method 2 (another item) is read too, so a kept
// item that uses it can be refused with a reason.
func parseHEIFIloc(j *job, m *heifMeta, data []byte, b isoBox) error {
	r := newHReader(data, b.start+b.hdr, b.end)
	ver, _, err := r.fullBox()
	if err != nil {
		return err
	}
	if ver > 2 {
		return fmt.Errorf("%w: iloc version %d", ErrUnsupported, ver)
	}
	sizes, err := r.u8()
	if err != nil {
		return err
	}
	offSize, lenSize := int(sizes>>4), int(sizes&15)
	sizes2, err := r.u8()
	if err != nil {
		return err
	}
	baseSize := int(sizes2 >> 4)
	idxSize := 0
	if ver >= 1 {
		idxSize = int(sizes2 & 15)
	}
	var count uint32
	if ver < 2 {
		v, err := r.u16()
		count = uint32(v)
		if err != nil {
			return err
		}
	} else if count, err = r.u32(); err != nil {
		return err
	}
	for i := uint32(0); i < count; i++ {
		if err := j.tick(); err != nil {
			return err
		}
		var id uint32
		if ver < 2 {
			v, err := r.u16()
			if err != nil {
				return err
			}
			id = uint32(v)
		} else if id, err = r.u32(); err != nil {
			return err
		}
		var method uint8
		if ver >= 1 {
			x, err := r.u16()
			if err != nil {
				return err
			}
			method = uint8(x & 15)
		}
		dataRef, err := r.u16()
		if err != nil {
			return err
		}
		base, err := r.uN(baseSize)
		if err != nil {
			return err
		}
		n, err := r.u16()
		if err != nil {
			return err
		}
		it, ok := m.byID[id]
		if !ok {
			return fmt.Errorf("%w: iloc names item %d, which is not in iinf", ErrMalformed, id)
		}
		if it.hasLoc {
			return fmt.Errorf("%w: item %d has two iloc entries", ErrMalformed, id)
		}
		it.hasLoc = true
		it.method = method
		it.dataRef = dataRef
		for k := 0; k < int(n); k++ {
			if err := j.tick(); err != nil {
				return err
			}
			if ver >= 1 && idxSize > 0 {
				if _, err := r.uN(idxSize); err != nil {
					return err
				}
			}
			off, err := r.uN(offSize)
			if err != nil {
				return err
			}
			length, err := r.uN(lenSize)
			if err != nil {
				return err
			}
			it.extents = append(it.extents, heifExtent{off: base + off, length: length})
		}
	}
	return nil
}

// parseHEIFIprp reads the property container and the property associations.
// Property boxes are kept whole; the association table is read per item.
func parseHEIFIprp(j *job, m *heifMeta, data []byte, b isoBox) error {
	kids, err := parseBoxes(j, data, b.start+b.hdr, b.end, 1)
	if err != nil {
		return err
	}
	var ipco, ipma *isoBox
	for i := range kids {
		switch kids[i].typ {
		case "ipco":
			ipco = &kids[i]
		case "ipma":
			ipma = &kids[i]
		default:
			j.remove(KindStructure, "iprp child "+kids[i].typ, 1)
		}
	}
	if ipco == nil {
		return fmt.Errorf("%w: iprp without ipco", ErrMalformed)
	}
	props, err := parseBoxes(j, data, ipco.start+ipco.hdr, ipco.end, 1)
	if err != nil {
		return err
	}
	for _, p := range props {
		m.props = append(m.props, heifProp{typ: p.typ, raw: data[p.start:p.end]})
	}
	if ipma == nil {
		return nil
	}
	return parseHEIFIpma(j, m, data, *ipma)
}

// parseHEIFIpma reads the item-to-property table. A property index of 0 means
// "no property" and is not an error; an index past the container is.
func parseHEIFIpma(j *job, m *heifMeta, data []byte, b isoBox) error {
	r := newHReader(data, b.start+b.hdr, b.end)
	ver, flags, err := r.fullBox()
	if err != nil {
		return err
	}
	n, err := r.u32()
	if err != nil {
		return err
	}
	for i := uint32(0); i < n; i++ {
		if err := j.tick(); err != nil {
			return err
		}
		var id uint32
		if ver < 1 {
			v, err := r.u16()
			if err != nil {
				return err
			}
			id = uint32(v)
		} else if id, err = r.u32(); err != nil {
			return err
		}
		cnt, err := r.u8()
		if err != nil {
			return err
		}
		it, ok := m.byID[id]
		if !ok {
			return fmt.Errorf("%w: ipma names item %d, which is not in iinf", ErrMalformed, id)
		}
		if len(it.assoc) > 0 {
			return fmt.Errorf("%w: item %d has two ipma entries", ErrMalformed, id)
		}
		for k := 0; k < int(cnt); k++ {
			if err := j.tick(); err != nil {
				return err
			}
			var a heifAssoc
			if flags&1 != 0 {
				v, err := r.u16()
				if err != nil {
					return err
				}
				a = heifAssoc{prop: int(v & 0x7FFF), essential: v&0x8000 != 0}
			} else {
				v, err := r.u8()
				if err != nil {
					return err
				}
				a = heifAssoc{prop: int(v & 0x7F), essential: v&0x80 != 0}
			}
			if a.prop < 1 || a.prop > len(m.props) {
				if a.prop == 0 {
					continue
				}
				return fmt.Errorf("%w: item %d refers to property %d, which does not exist", ErrMalformed, id, a.prop)
			}
			it.assoc = append(it.assoc, a)
		}
	}
	return nil
}

// parseHEIFIref reads the references between items. Each child box is one
// reference of a type, from one item to one or more items.
func parseHEIFIref(j *job, m *heifMeta, data []byte, b isoBox) error {
	r := newHReader(data, b.start+b.hdr, b.end)
	ver, _, err := r.fullBox()
	if err != nil {
		return err
	}
	kids, err := parseBoxes(j, data, r.pos, b.end, 1)
	if err != nil {
		return err
	}
	for _, k := range kids {
		kr := newHReader(data, k.start+k.hdr, k.end)
		var from uint32
		if ver == 0 {
			v, err := kr.u16()
			if err != nil {
				return err
			}
			from = uint32(v)
		} else if from, err = kr.u32(); err != nil {
			return err
		}
		cnt, err := kr.u16()
		if err != nil {
			return err
		}
		if cnt == 0 {
			return fmt.Errorf("%w: item %d has a %q reference to nothing", ErrMalformed, from, k.typ)
		}
		ref := heifRef{typ: k.typ, from: from}
		for i := 0; i < int(cnt); i++ {
			var to uint32
			if ver == 0 {
				v, err := kr.u16()
				if err != nil {
					return err
				}
				to = uint32(v)
			} else if to, err = kr.u32(); err != nil {
				return err
			}
			ref.to = append(ref.to, to)
		}
		m.refs = append(m.refs, ref)
	}
	return nil
}

// parseHEIFGrpl reads entity groups. Each group lists item ids; a group is kept
// only when all its members are.
func parseHEIFGrpl(j *job, m *heifMeta, data []byte, b isoBox) error {
	kids, err := parseBoxes(j, data, b.start+b.hdr, b.end, 1)
	if err != nil {
		return err
	}
	for _, k := range kids {
		r := newHReader(data, k.start+k.hdr, k.end)
		if _, _, err := r.fullBox(); err != nil {
			return err
		}
		id, err := r.u32()
		if err != nil {
			return err
		}
		n, err := r.u32()
		if err != nil {
			return err
		}
		g := heifGroup{typ: k.typ, id: id}
		for i := uint32(0); i < n; i++ {
			v, err := r.u32()
			if err != nil {
				return err
			}
			g.members = append(g.members, v)
		}
		m.groups = append(m.groups, g)
	}
	return nil
}

// checkHEIFDinf accepts a data information box only when every data reference
// is self-contained. An external URL or file name is never copied.
func checkHEIFDinf(j *job, data []byte, b isoBox) error {
	kids, err := parseBoxes(j, data, b.start+b.hdr, b.end, 1)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if k.typ != "dref" {
			return fmt.Errorf("%w: dinf child %q", ErrUnsupported, k.typ)
		}
		r := newHReader(data, k.start+k.hdr, k.end)
		if _, _, err := r.fullBox(); err != nil {
			return err
		}
		n, err := r.u32()
		if err != nil {
			return err
		}
		refs, err := parseBoxes(j, data, r.pos, k.end, 1)
		if err != nil {
			return err
		}
		if uint32(len(refs)) != n {
			return fmt.Errorf("%w: dref entry count", ErrMalformed)
		}
		for _, ref := range refs {
			if ref.typ != "url " && ref.typ != "urn " {
				return fmt.Errorf("%w: data reference %q", ErrUnsupported, ref.typ)
			}
			rr := newHReader(data, ref.start+ref.hdr, ref.end)
			_, flags, err := rr.fullBox()
			if err != nil {
				return err
			}
			if flags&1 == 0 || rr.left() != 0 {
				return fmt.Errorf("%w: external data reference", ErrUnsupported)
			}
		}
	}
	return nil
}
