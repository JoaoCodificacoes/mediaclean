package clean

import (
	"encoding/binary"
	"fmt"
)

// assemble builds the output file. Offsets are computed first: the meta box
// size does not depend on the offset values, because every offset field has a
// fixed width. The meta box is then built again with the real offsets.
//
// Items in construction method 0 are copied into the one mdat, in item id
// order, and their iloc offsets are absolute. Items in method 1 are copied into
// the idat box and their offsets are relative to it.
func (o *heifOut) assemble(ftyp []byte, inLen uint64) ([]byte, error) {
	var idat []byte
	idatOff := map[uint32]uint64{}
	var mdat []byte
	mdatOff := map[uint32]uint64{}
	hasIdat := false
	for _, it := range o.items {
		switch it.it.method {
		case 0:
			mdatOff[it.it.id] = uint64(len(mdat))
			mdat = append(mdat, it.payload...)
		case 1:
			hasIdat = true
			idatOff[it.it.id] = uint64(len(idat))
			idat = append(idat, it.payload...)
		}
	}
	offSize, lenSize := 4, 4
	if inLen >= 1<<31 {
		offSize, lenSize = 8, 8
	}
	zero := map[uint32]uint64{}
	for _, it := range o.items {
		zero[it.it.id] = 0
	}
	metaLen, err := o.meta(zero, idat, hasIdat, offSize, lenSize)
	if err != nil {
		return nil, err
	}
	mdatHead := 8
	if uint64(len(mdat))+8 > 0xFFFFFFFF {
		mdatHead = 16
	}
	base := uint64(len(ftyp)) + uint64(len(metaLen)) + uint64(mdatHead)
	offs := map[uint32]uint64{}
	for id, off := range mdatOff {
		offs[id] = base + off
	}
	for id, off := range idatOff {
		offs[id] = off
	}
	meta, err := o.meta(offs, idat, hasIdat, offSize, lenSize)
	if err != nil {
		return nil, err
	}
	if len(meta) != len(metaLen) {
		return nil, fmt.Errorf("clean: HEIF meta size changed between passes")
	}
	out := make([]byte, 0, len(ftyp)+len(meta)+mdatHead+len(mdat))
	out = append(out, ftyp...)
	out = append(out, meta...)
	if len(mdat) > 0 {
		if mdatHead == 8 {
			out = appendBox(out, "mdat", mdat)
		} else {
			out = binary.BigEndian.AppendUint32(out, 1)
			out = append(out, "mdat"...)
			out = binary.BigEndian.AppendUint64(out, uint64(16+len(mdat)))
			out = append(out, mdat...)
		}
	}
	return out, nil
}

// meta builds the meta box for the given offsets. It returns an error when an
// offset does not fit its field.
func (o *heifOut) meta(offs map[uint32]uint64, idat []byte, hasIdat bool, offSize, lenSize int) ([]byte, error) {
	var kids []byte
	kids = append(kids, hdlrBox()...)
	if o.dinf != nil {
		kids = append(kids, o.dinf...)
	}
	kids = append(kids, pitmBox(o.primary)...)
	iloc, err := o.ilocBox(offs, offSize, lenSize)
	if err != nil {
		return nil, err
	}
	kids = append(kids, iloc...)
	kids = append(kids, o.iinfBox()...)
	if len(o.refs) > 0 {
		kids = append(kids, o.irefBox()...)
	}
	kids = append(kids, o.iprpBox()...)
	if hasIdat {
		kids = append(kids, boxBytes("idat", idat)...)
	}
	if len(o.groups) > 0 {
		kids = append(kids, o.grplBox()...)
	}
	return fullBoxBytes("meta", 0, 0, kids), nil
}

// fullBoxBytes builds a FullBox: header, version and flags, then the body.
func fullBoxBytes(typ string, ver uint8, flags uint32, body []byte) []byte {
	p := []byte{ver, byte(flags >> 16), byte(flags >> 8), byte(flags)}
	return appendBox(nil, typ, append(p, body...))
}

// maxID returns the largest item id of the output, which picks the field sizes.
func (o *heifOut) maxID() uint32 {
	var m uint32
	for _, it := range o.items {
		if it.it.id > m {
			m = it.it.id
		}
	}
	return m
}

// hdlrBox writes the picture handler with an empty name. The name is free text
// that a writer can fill with the software name.
func hdlrBox() []byte {
	var b []byte
	b = binary.BigEndian.AppendUint32(b, 0) // pre_defined
	b = append(b, "pict"...)
	b = append(b, make([]byte, 12)...) // reserved
	b = append(b, 0)                   // empty name
	return fullBoxBytes("hdlr", 0, 0, b)
}

// pitmBox writes the primary item id, in 16 bits when it fits.
func pitmBox(id uint32) []byte {
	if id <= 0xFFFF {
		return fullBoxBytes("pitm", 0, 0, binary.BigEndian.AppendUint16(nil, uint16(id)))
	}
	return fullBoxBytes("pitm", 1, 0, binary.BigEndian.AppendUint32(nil, id))
}

// ilocBox writes one extent per item that has data. Version 0 is used when every item is in
// the file and ids fit 16 bits; version 1 adds construction methods; version 2
// adds 32-bit ids.
func (o *heifOut) ilocBox(offs map[uint32]uint64, offSize, lenSize int) ([]byte, error) {
	ver := uint8(0)
	for _, it := range o.items {
		if it.it.method != 0 {
			ver = 1
		}
	}
	if o.maxID() > 0xFFFF {
		ver = 2
	}
	var b []byte
	b = append(b, byte(offSize<<4|lenSize), 0)
	if ver < 2 {
		b = binary.BigEndian.AppendUint16(b, uint16(len(o.items)))
	} else {
		b = binary.BigEndian.AppendUint32(b, uint32(len(o.items)))
	}
	for _, it := range o.items {
		id := it.it.id
		if ver < 2 {
			b = binary.BigEndian.AppendUint16(b, uint16(id))
		} else {
			b = binary.BigEndian.AppendUint32(b, id)
		}
		if ver >= 1 {
			b = binary.BigEndian.AppendUint16(b, uint16(it.it.method))
		}
		b = binary.BigEndian.AppendUint16(b, 0) // data reference index
		if len(it.payload) == 0 {
			b = binary.BigEndian.AppendUint16(b, 0) // identity item: no extent
			continue
		}
		b = binary.BigEndian.AppendUint16(b, 1) // one extent
		off := offs[id]
		length := uint64(len(it.payload))
		if offSize == 4 && off > 0xFFFFFFFF || lenSize == 4 && length > 0xFFFFFFFF {
			return nil, fmt.Errorf("clean: HEIF offset or length does not fit its field")
		}
		b = appendSized(b, off, offSize)
		b = appendSized(b, length, lenSize)
	}
	return fullBoxBytes("iloc", ver, 0, b), nil
}

// appendSized writes v in n bytes (4 or 8).
func appendSized(b []byte, v uint64, n int) []byte {
	if n == 8 {
		return binary.BigEndian.AppendUint64(b, v)
	}
	return binary.BigEndian.AppendUint32(b, uint32(v))
}

// iinfBox writes one infe per kept item. The name is left empty: it is free
// text. The hidden flag is kept, because it is a display setting.
func (o *heifOut) iinfBox() []byte {
	ver := uint8(0)
	var count []byte
	if len(o.items) > 0xFFFF {
		ver = 1
		count = binary.BigEndian.AppendUint32(nil, uint32(len(o.items)))
	} else {
		count = binary.BigEndian.AppendUint16(nil, uint16(len(o.items)))
	}
	b := count
	for _, it := range o.items {
		var infe []byte
		if it.it.id > 0xFFFF {
			infe = binary.BigEndian.AppendUint32(infe, it.it.id)
		} else {
			infe = binary.BigEndian.AppendUint16(infe, uint16(it.it.id))
		}
		infe = binary.BigEndian.AppendUint16(infe, 0) // protection index
		infe = append(infe, it.it.typ...)
		infe = append(infe, 0) // empty name
		v := uint8(2)
		if it.it.id > 0xFFFF {
			v = 3
		}
		var flags uint32
		if it.it.hidden {
			flags = 1
		}
		b = append(b, fullBoxBytes("infe", v, flags, infe)...)
	}
	return fullBoxBytes("iinf", ver, 0, b)
}

// irefBox writes the kept references, one box per reference.
func (o *heifOut) irefBox() []byte {
	ver := uint8(0)
	if o.maxID() > 0xFFFF {
		ver = 1
	}
	var b []byte
	for _, r := range o.refs {
		var body []byte
		if ver == 0 {
			body = binary.BigEndian.AppendUint16(body, uint16(r.from))
		} else {
			body = binary.BigEndian.AppendUint32(body, r.from)
		}
		body = binary.BigEndian.AppendUint16(body, uint16(len(r.to)))
		for _, to := range r.to {
			if ver == 0 {
				body = binary.BigEndian.AppendUint16(body, uint16(to))
			} else {
				body = binary.BigEndian.AppendUint32(body, to)
			}
		}
		b = appendBox(b, r.typ, body)
	}
	return fullBoxBytes("iref", ver, 0, b)
}

// iprpBox writes the kept properties and the association table.
func (o *heifOut) iprpBox() []byte {
	var ipco []byte
	for _, p := range o.props {
		ipco = append(ipco, p.raw...)
	}
	ipmaBody := []byte{}
	count := 0
	wide := false
	for _, it := range o.items {
		for _, a := range it.assoc {
			if a.prop > 127 {
				wide = true
			}
		}
	}
	for _, it := range o.items {
		if len(it.assoc) == 0 {
			continue
		}
		count++
		if o.maxID() > 0xFFFF {
			ipmaBody = binary.BigEndian.AppendUint32(ipmaBody, it.it.id)
		} else {
			ipmaBody = binary.BigEndian.AppendUint16(ipmaBody, uint16(it.it.id))
		}
		ipmaBody = append(ipmaBody, byte(len(it.assoc)))
		for _, a := range it.assoc {
			if wide {
				v := uint16(a.prop)
				if a.essential {
					v |= 0x8000
				}
				ipmaBody = binary.BigEndian.AppendUint16(ipmaBody, v)
			} else {
				v := byte(a.prop)
				if a.essential {
					v |= 0x80
				}
				ipmaBody = append(ipmaBody, v)
			}
		}
	}
	var ipma []byte
	ver := uint8(0)
	if o.maxID() > 0xFFFF {
		ver = 1
	}
	var flags uint32
	if wide {
		flags = 1
	}
	ipma = append(ipma, binary.BigEndian.AppendUint32(nil, uint32(count))...)
	ipma = append(ipma, ipmaBody...)
	var body []byte
	body = append(body, appendBox(nil, "ipco", ipco)...)
	body = append(body, fullBoxBytes("ipma", ver, flags, ipma)...)
	return appendBox(nil, "iprp", body)
}

// grplBox writes the kept entity groups.
func (o *heifOut) grplBox() []byte {
	var b []byte
	for _, g := range o.groups {
		var body []byte
		body = binary.BigEndian.AppendUint32(body, g.id)
		body = binary.BigEndian.AppendUint32(body, uint32(len(g.members)))
		for _, id := range g.members {
			body = binary.BigEndian.AppendUint32(body, id)
		}
		b = append(b, fullBoxBytes(g.typ, 0, 0, body)...)
	}
	return appendBox(nil, "grpl", b)
}
