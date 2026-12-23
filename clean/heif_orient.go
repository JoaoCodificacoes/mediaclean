package clean

import "fmt"

// Orientation in HEIF comes from the irot and imir properties. An Exif
// orientation tag describes the same picture transforms for viewers that read
// Exif instead. Before the Exif item is dropped, its orientation is written as
// irot/imir properties on the picture it describes, so no viewer turns the
// picture. Transforms are compared as group elements, never as raw numbers.
//
// A transform is written as state {rot, flip}: rotate counter-clockwise by
// rot*90 degrees, then flip top to bottom when flip is 1. Every one of the
// eight orientations has this form. imir with axis LR is the flip-top-bottom
// state after a half turn.

// heifXform is one of the eight orientations of a picture.
type heifXform struct {
	rot  int // counter-clockwise quarter turns, 0 to 3
	flip int // 0 or 1: flip top to bottom after the turn
}

// heifIMirTB is the imir axis value that flips top to bottom. HEIF writes
// axis 0 for a vertical mirror line, which is what libheif applies as a flip
// of the rows; a test checks this against libheif output.
const heifIMirTB = 0

func (s heifXform) rotBy(k int) heifXform {
	return heifXform{rot: (s.rot + k) & 3, flip: s.flip}
}

func (s heifXform) flipTB() heifXform {
	return heifXform{rot: (4 - s.rot) & 3, flip: s.flip ^ 1}
}

// flipLR is a flip left to right: a half turn, then a flip top to bottom.
func (s heifXform) flipLR() heifXform {
	return s.rotBy(2).flipTB()
}

// exifXform gives the transform of an Exif orientation value 1 to 8, written
// as a sequence of operations applied to the stored picture. ok is false for
// any other value.
func exifXform(o uint16) (heifXform, bool) {
	id := heifXform{}
	switch o {
	case 1:
		return id, true
	case 2:
		return id.flipLR(), true
	case 3:
		return id.rotBy(2), true
	case 4:
		return id.flipTB(), true
	case 5:
		return id.rotBy(1).flipTB(), true
	case 6:
		return id.rotBy(3), true
	case 7:
		return id.rotBy(3).flipTB(), true
	case 8:
		return id.rotBy(1), true
	}
	return id, false
}

// itemXform reads the transform of an item from its irot and imir properties,
// applied in the order the ipma table lists them. has is false when the item
// has no such property; clap reports a crop, which the writer cannot combine
// with an added rotation.
func itemXform(m *heifMeta, it *heifItem) (s heifXform, has, clap bool, err error) {
	for _, a := range it.assoc {
		p := m.props[a.prop-1]
		switch p.typ {
		case "irot":
			body := propPayload(p.raw)
			if len(body) < 1 {
				return s, has, clap, fmt.Errorf("%w: short irot", ErrMalformed)
			}
			s = s.rotBy(int(body[0] & 3))
			has = true
		case "imir":
			body := propPayload(p.raw)
			if len(body) < 1 {
				return s, has, clap, fmt.Errorf("%w: short imir", ErrMalformed)
			}
			if body[0]&1 == heifIMirTB {
				s = s.flipTB()
			} else {
				s = s.flipLR()
			}
			has = true
		case "clap":
			clap = true
		}
	}
	return s, has, clap, nil
}

// xformProps writes a transform as irot then imir properties, in that order.
// The flip is always the top-to-bottom mirror, so the result is exact for any
// state. The properties are built as whole boxes.
func xformProps(s heifXform) []heifProp {
	var out []heifProp
	if s.flip == 0 {
		if s.rot != 0 {
			out = append(out, heifProp{typ: "irot", raw: boxBytes("irot", []byte{byte(s.rot)})})
		}
		return out
	}
	// Flip-top-bottom after a turn by k: the turn that precedes the flip is
	// the one that leaves rot after the flip, which is (4-rot) mod 4.
	k := (4 - s.rot) & 3
	if k != 0 {
		out = append(out, heifProp{typ: "irot", raw: boxBytes("irot", []byte{byte(k)})})
	}
	mirror := byte(heifIMirTB)
	out = append(out, heifProp{typ: "imir", raw: boxBytes("imir", []byte{mirror})})
	return out
}

// boxBytes builds a plain box with the given type and payload.
func boxBytes(typ string, payload []byte) []byte {
	return appendBox(nil, typ, payload)
}

// propPayload returns the body of a property box, after its header.
func propPayload(raw []byte) []byte {
	if len(raw) >= 16 && be32(raw, 0) == 1 {
		return raw[16:]
	}
	if len(raw) < 8 {
		return nil
	}
	return raw[8:]
}
