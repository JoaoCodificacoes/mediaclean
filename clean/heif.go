package clean

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// cleanHEIF cleans a still HEIC, HEIF or AVIF file. The file is rebuilt as
// ftyp, one meta box and one mdat. Only the items that display the picture are
// kept (the primary picture, its derived grids and overlays, alpha, and the HDR
// gain map), with their bytes copied from wherever iloc points. Everything else
// is dropped and listed: Exif and XMP items, C2PA manifests, thumbnails, depth
// maps and portrait mattes, and unknown items. Orientation from Exif is written
// as irot/imir first, so the picture is not turned.
//
// Image sequences (a moov box) are refused for now.
func cleanHEIF(j *job, data []byte) ([]byte, error) {
	top, trailing, err := parseTopLevel(j, data)
	if err != nil {
		return nil, err
	}
	if trailing > 0 {
		j.remove(KindTrailing, "after the last top-level box", trailing)
	}
	if len(top) == 0 || top[0].typ != "ftyp" {
		return nil, fmt.Errorf("%w: HEIF file does not start with ftyp", ErrMalformed)
	}
	ftyp := data[top[0].start:top[0].end]
	var meta isoBox
	metas := 0
	for i, b := range top {
		switch b.typ {
		case "ftyp":
			if i != 0 {
				j.remove(KindUnknownBlock, "second ftyp box", 1)
			}
		case "meta":
			metas++
			meta = b
		case "mdat":
		case "free", "skip":
			j.remove(KindPadding, "top-level "+b.typ+" box", 1)
		case "uuid":
			j.remove(KindProvenance, "top-level uuid box", 1)
		case "moov":
			return nil, fmt.Errorf("%w: HEIF image sequences (moov) are not supported yet", ErrUnsupported)
		case "mini":
			return nil, fmt.Errorf("%w: compact HEIF header (mini box) is not supported yet", ErrUnsupported)
		default:
			j.remove(KindUnknownBlock, "top-level "+b.typ+" box", 1)
		}
	}
	if metas != 1 {
		return nil, fmt.Errorf("%w: %d meta boxes, want one", ErrMalformed, metas)
	}
	m, err := parseHEIFMeta(j, data, meta)
	if err != nil {
		return nil, err
	}
	keep, err := planHEIF(m)
	if err != nil {
		return nil, err
	}
	if err := analyzeExif(j, data, m, keep); err != nil {
		return nil, err
	}
	reportDroppedItems(j, m, keep)
	return writeHEIF(j, data, ftyp, m, keep)
}

// Auxiliary image types (auxC) that are kept. Depth maps, disparity maps and
// portrait mattes are dropped: they describe more of the scene than the visible
// picture, and the picture does not need them.
const (
	auxAlphaHEVC    = "urn:mpeg:hevc:2015:auxid:1"
	auxAlphaCICP    = "urn:mpeg:mpegB:cicp:systems:auxiliary:alpha"
	auxGainMapApple = "urn:com:apple:photo:2020:aux:hdrgainmap"
	auxGainMapISO   = "urn:iso:std:iso:ts:21496:-1"
)

// heifKind groups the item types this cleaner can keep.
type heifKind int

const (
	heifOther heifKind = iota
	heifHEVC
	heifAV1
	heifDerived
)

func kindOfHEIFItem(typ string) heifKind {
	switch typ {
	case "hvc1", "hev1":
		return heifHEVC
	case "av01":
		return heifAV1
	case "grid", "iden", "iovl", "tmap":
		return heifDerived
	}
	return heifOther
}

// heifPropKeep lists the property types kept. Anything else (user description,
// alt text, UUID properties, unknown types) is dropped when no kept item needs
// it.
var heifPropKeep = map[string]bool{
	"ispe": true, "pixi": true, "pasp": true, "clap": true, "irot": true, "imir": true,
	"colr": true, "hvcC": true, "av1C": true, "auxC": true, "clli": true, "mdcv": true,
	"cclv": true, "amve": true, "a1lx": true, "a1op": true, "lsel": true, "rloc": true,
	"lhvC": true, "iscl": true,
}

// auxType returns the auxC type string of an item, or "" when it has none.
func auxType(m *heifMeta, it *heifItem) string {
	for _, a := range it.assoc {
		p := m.props[a.prop-1]
		if p.typ != "auxC" {
			continue
		}
		body := propPayload(p.raw)
		if len(body) < 4 {
			return ""
		}
		s := body[4:]
		end := 0
		for end < len(s) && s[end] != 0 {
			end++
		}
		return string(s[:end])
	}
	return ""
}

// isKeptAux reports whether an auxiliary image type is kept for display.
func isKeptAux(t string) bool {
	switch t {
	case auxAlphaHEVC, auxAlphaCICP, auxGainMapApple, auxGainMapISO:
		return true
	}
	return false
}

// planHEIF chooses the items to keep: the primary item, what it derives from
// (dimg, base, prem), and auxiliary images (auxl) of kept items whose type is
// kept. A kept item of a type this cleaner cannot handle refuses the file.
func planHEIF(m *heifMeta) (map[uint32]bool, error) {
	keep := map[uint32]bool{m.primary: true}
	for changed := true; changed; {
		changed = false
		for _, r := range m.refs {
			switch {
			case keep[r.from] && (r.typ == "dimg" || r.typ == "base" || r.typ == "prem"):
				for _, to := range r.to {
					if _, ok := m.byID[to]; !ok {
						return nil, fmt.Errorf("%w: item %d refers to missing item %d", ErrMalformed, r.from, to)
					}
					if !keep[to] {
						keep[to] = true
						changed = true
					}
				}
			case r.typ == "auxl" && !keep[r.from] && len(r.to) > 0 && keep[r.to[0]]:
				it := m.byID[r.from]
				if it != nil && kindOfHEIFItem(it.typ) != heifOther && isKeptAux(auxType(m, it)) {
					keep[r.from] = true
					changed = true
				}
			}
		}
	}
	for id := range keep {
		it := m.byID[id]
		if it == nil || kindOfHEIFItem(it.typ) == heifOther {
			typ := ""
			if it != nil {
				typ = it.typ
			}
			return nil, fmt.Errorf("%w: kept item %d has type %q, which is not supported", ErrUnsupported, id, typ)
		}
	}
	return keep, nil
}

// reportDroppedItems lists every item that is not kept, by what it is.
func reportDroppedItems(j *job, m *heifMeta, keep map[uint32]bool) {
	thumbs := map[uint32]bool{}
	for _, r := range m.refs {
		if r.typ == "thmb" {
			thumbs[r.from] = true
		}
	}
	for _, it := range m.items {
		if keep[it.id] {
			continue
		}
		switch {
		case thumbs[it.id]:
			j.remove(KindThumbnail, fmt.Sprintf("thumbnail item %d", it.id), 1)
		case it.typ == "Exif":
			// Reported by analyzeExif.
		case it.typ == "mime":
			j.remove(KindXMP, fmt.Sprintf("metadata item %d (MIME)", it.id), 1)
		case it.typ == "jumb" || it.typ == "uri ":
			j.remove(KindProvenance, fmt.Sprintf("item %d (%s)", it.id, it.typ), 1)
		case kindOfHEIFItem(it.typ) != heifOther && auxType(m, it) != "":
			t := auxType(m, it)
			j.remove(KindAuxiliary, fmt.Sprintf("auxiliary image %d (%s)", it.id, t), 1)
		default:
			j.remove(KindUnknownBlock, fmt.Sprintf("item %d (type %q)", it.id, it.typ), 1)
		}
	}
}

// itemData returns the bytes of an item: the extents of construction method 0
// (file) or 1 (idat), concatenated. Other methods and external data references
// are refused.
func itemData(m *heifMeta, data []byte, it *heifItem) ([]byte, error) {
	if !it.hasLoc {
		return nil, fmt.Errorf("%w: item %d has no data location", ErrMalformed, it.id)
	}
	if it.dataRef != 0 {
		return nil, fmt.Errorf("%w: item %d uses an external data reference", ErrUnsupported, it.id)
	}
	var src []byte
	switch it.method {
	case 0:
		src = data
	case 1:
		if !m.hasIdat {
			return nil, fmt.Errorf("%w: item %d is in idat, which is missing", ErrMalformed, it.id)
		}
		src = m.idat
	default:
		return nil, fmt.Errorf("%w: item %d uses construction method %d", ErrUnsupported, it.id, it.method)
	}
	var out []byte
	for _, e := range it.extents {
		if e.off > uint64(len(src)) || e.length > uint64(len(src))-e.off {
			return nil, fmt.Errorf("%w: item %d extent runs past its source", ErrMalformed, it.id)
		}
		out = append(out, src[e.off:e.off+e.length]...)
	}
	return out, nil
}

// findProp returns the first property of a type linked to an item.
func findProp(m *heifMeta, it *heifItem, typ string) (heifProp, bool) {
	for _, a := range it.assoc {
		if p := m.props[a.prop-1]; p.typ == typ {
			return p, true
		}
	}
	return heifProp{}, false
}

// hvcLenSize returns the NAL length size of an HEVC item from its hvcC property.
func hvcLenSize(m *heifMeta, it *heifItem) (int, error) {
	p, ok := findProp(m, it, "hvcC")
	if !ok {
		return 0, fmt.Errorf("%w: HEVC item %d has no hvcC", ErrMalformed, it.id)
	}
	body := propPayload(p.raw)
	if len(body) < 22 {
		return 0, fmt.Errorf("%w: short hvcC", ErrMalformed)
	}
	return int(body[21]&3) + 1, nil
}

// analyzeExif reads the Exif items. Their findings are reported and the items
// are dropped. Their orientation is written as irot/imir on each kept picture
// they describe, unless the picture already has transforms, in which case the
// irot/imir transforms win (they are what decoders apply) and a conflict is
// reported.
func analyzeExif(j *job, data []byte, m *heifMeta, keep map[uint32]bool) error {
	for _, it := range m.items {
		if it.typ != "Exif" {
			continue
		}
		payload, err := itemData(m, data, it)
		if err != nil {
			return err
		}
		if len(payload) < 4 {
			j.remove(KindUnknownBlock, fmt.Sprintf("Exif item %d (too short)", it.id), 1)
			continue
		}
		off := uint64(binary.BigEndian.Uint32(payload))
		if 4+off > uint64(len(payload)) {
			j.remove(KindUnknownBlock, fmt.Sprintf("Exif item %d (TIFF offset past the item)", it.id), 1)
			continue
		}
		trial := newJob(j.ctx, j.opts, j.format)
		trial.depth = j.depth
		trial.shared = j.shared
		orient, err := tallyExif(trial, payload[4+off:], fmt.Sprintf("Exif item %d", it.id))
		j.absorb(trial)
		if err != nil {
			return err
		}
		j.remove(KindStructure, fmt.Sprintf("Exif item %d (metadata block)", it.id), 1)
		if orient == 0 {
			continue
		}
		want, ok := exifXform(orient)
		if !ok {
			continue
		}
		for _, r := range m.refs {
			if r.from != it.id || r.typ != "cdsc" {
				continue
			}
			for _, to := range r.to {
				if !keep[to] {
					continue
				}
				if err := applyExifXform(j, m, m.byID[to], want); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// applyExifXform makes a kept picture carry the transform an Exif orientation
// describes. Pictures with no transform get irot/imir properties. Pictures that
// already have one keep theirs, and a difference is reported.
func applyExifXform(j *job, m *heifMeta, it *heifItem, want heifXform) error {
	cur, has, clap, err := itemXform(m, it)
	if err != nil {
		return err
	}
	if has {
		if cur != want {
			j.remove(KindOrientation, "Exif orientation differs from irot/imir (Exif dropped, irot/imir kept)", 1)
		}
		return nil
	}
	if want == (heifXform{}) {
		return nil
	}
	if clap {
		return fmt.Errorf("%w: item %d has a crop and an Exif orientation", ErrUnsupported, it.id)
	}
	for _, p := range xformProps(want) {
		m.props = append(m.props, p)
		it.assoc = append(it.assoc, heifAssoc{prop: len(m.props), essential: true})
	}
	j.keep(KindOrientation, fmt.Sprintf("Exif orientation written as irot/imir on item %d", it.id), 1)
	return nil
}

// propFilter returns the filtered property boxes that are kept and the new
// index of each kept original property. A property is kept when a kept item
// links to it and its type is in the allow-list. Filtering can drop a property
// too (an ICC profile under DropColorProfile, or one that cannot be parsed).
func propFilter(j *job, m *heifMeta, keep map[uint32]bool) ([]heifProp, map[int]int, error) {
	used := map[int]bool{}
	for id := range keep {
		for _, a := range m.byID[id].assoc {
			used[a.prop] = true
		}
	}
	var out []heifProp
	newIdx := map[int]int{}
	for i, p := range m.props {
		idx := i + 1
		if !used[idx] {
			j.remove(KindStructure, "properties of removed items ("+p.typ+")", 1)
			continue
		}
		if !heifPropKeep[p.typ] {
			switch p.typ {
			case "udes", "altt":
				j.remove(KindComment, p.typ+" text property", 1)
			case "uuid":
				j.remove(KindProvenance, "uuid property", 1)
			default:
				j.remove(KindUnknownBlock, "property "+p.typ, 1)
			}
			continue
		}
		raw, ok, err := filterHEIFProp(j, p)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			continue
		}
		out = append(out, heifProp{typ: p.typ, raw: raw})
		newIdx[idx] = len(out)
	}
	return out, newIdx, nil
}

// filterHEIFProp applies the content rules to one kept property. ok is false
// when the property is dropped.
func filterHEIFProp(j *job, p heifProp) ([]byte, bool, error) {
	body := propPayload(p.raw)
	switch p.typ {
	case "hvcC":
		nb, _, err := filterHVCC(j, body)
		if err != nil {
			return nil, false, err
		}
		j.keep(KindStructure, "HEVC configuration and parameter sets (hvcC)", 1)
		return boxBytes("hvcC", nb), true, nil
	case "av1C":
		if len(body) < 4 {
			return nil, false, fmt.Errorf("%w: short av1C", ErrMalformed)
		}
		obus, err := filterAV1OBUs(j, body[4:])
		if err != nil {
			return nil, false, err
		}
		j.keep(KindStructure, "AV1 configuration (av1C)", 1)
		return boxBytes("av1C", append(append([]byte{}, body[:4]...), obus...)), true, nil
	case "colr":
		if len(body) < 4 {
			return nil, false, fmt.Errorf("%w: short colr", ErrMalformed)
		}
		switch string(body[:4]) {
		case "nclx":
			j.keep(KindColorProfile, "colr nclx (colour primaries, transfer, matrix)", 1)
			return p.raw, true, nil
		case "prof", "rICC":
			if j.opts.DropColorProfile {
				j.remove(KindColorProfile, "ICC colour profile (dropped by option)", 1)
				return nil, false, nil
			}
			scrubbed, ok := scrubICC(j, body[4:])
			if !ok {
				j.remove(KindColorProfile, "ICC colour profile could not be parsed (dropped)", 1)
				return nil, false, nil
			}
			j.keep(KindColorProfile, "ICC colour profile (identifying fields cleared)", 1)
			return boxBytes("colr", append(append([]byte{}, body[:4]...), scrubbed...)), true, nil
		}
		j.remove(KindUnknownBlock, "colr of unknown type", 1)
		return nil, false, nil
	case "clli", "mdcv", "cclv":
		j.keep(KindColorProfile, p.typ+" HDR metadata kept", 1)
	case "auxC":
		j.keep(KindAuxiliary, "auxiliary image type kept (alpha or gain map)", 1)
	}
	return p.raw, true, nil
}

// writeHEIF builds the output: ftyp, a rebuilt meta box, and one mdat with the
// kept items in item id order.
func writeHEIF(j *job, data []byte, ftyp []byte, m *heifMeta, keep map[uint32]bool) ([]byte, error) {
	ids := make([]uint32, 0, len(keep))
	for id := range keep {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })

	props, newIdx, err := propFilter(j, m, keep)
	if err != nil {
		return nil, err
	}
	for _, p := range props {
		if p.typ == "irot" || p.typ == "imir" {
			j.keep(KindOrientation, "irot/imir transforms kept (decoders apply them)", 1)
			break
		}
	}
	if m.handlerName != "" {
		j.remove(KindSoftware, "handler name", 1)
	}
	for _, id := range ids {
		if n := m.byID[id].name; n != "" {
			j.remove(KindTags, fmt.Sprintf("item %d name", id), 1)
		}
	}
	o := &heifOut{primary: m.primary, dinf: m.dinf, props: props}
	var total uint64
	for _, id := range ids {
		it := m.byID[id]
		raw, err := itemData(m, data, it)
		if err != nil {
			return nil, err
		}
		switch kindOfHEIFItem(it.typ) {
		case heifHEVC:
			n, err := hvcLenSize(m, it)
			if err != nil {
				return nil, err
			}
			raw, err = filterHEVCUnits(j, raw, n)
			if err != nil {
				return nil, err
			}
		case heifAV1:
			raw, err = filterAV1OBUs(j, raw)
			if err != nil {
				return nil, err
			}
		}
		assoc, err := remapAssoc(it, newIdx, keep, m)
		if err != nil {
			return nil, err
		}
		total += uint64(len(raw))
		if total > uint64(j.opts.MaxInputBytes) {
			return nil, fmt.Errorf("%w: output exceeds the input size limit", ErrLimit)
		}
		o.items = append(o.items, heifOutItem{it: it, payload: raw, assoc: assoc})
	}
	o.refs = keptRefs(m, keep)
	o.groups = keptGroups(j, m, keep)
	return o.assemble(ftyp, uint64(len(data)))
}

// heifOut holds what the writer emits.
type heifOut struct {
	primary uint32
	dinf    []byte
	props   []heifProp
	items   []heifOutItem
	refs    []heifRef
	groups  []heifGroup
}

// heifOutItem is one kept item, with its filtered bytes and remapped properties.
type heifOutItem struct {
	it      *heifItem
	payload []byte
	assoc   []heifAssoc
}

// remapAssoc returns the item's property links under the new indices. A link
// to a dropped property that is essential refuses the file; any other link to
// a dropped property is simply removed.
func remapAssoc(it *heifItem, newIdx map[int]int, keep map[uint32]bool, m *heifMeta) ([]heifAssoc, error) {
	var out []heifAssoc
	for _, a := range it.assoc {
		ni, ok := newIdx[a.prop]
		if !ok {
			if a.essential {
				return nil, fmt.Errorf("%w: item %d needs property %s, which is not kept", ErrUnsupported, it.id, m.props[a.prop-1].typ)
			}
			continue
		}
		out = append(out, heifAssoc{prop: ni, essential: a.essential})
	}
	return out, nil
}

// keptRefs returns the references between kept items, of the types this
// cleaner keeps. A reference of a kept type to a dropped item is not possible
// after planning; it is dropped if it were.
func keptRefs(m *heifMeta, keep map[uint32]bool) []heifRef {
	var out []heifRef
	for _, r := range m.refs {
		if !keep[r.from] {
			continue
		}
		switch r.typ {
		case "dimg", "auxl", "base", "prem":
		default:
			continue
		}
		ok := true
		for _, to := range r.to {
			ok = ok && keep[to]
		}
		if ok {
			out = append(out, r)
		}
	}
	return out
}

// keptGroups keeps an entity group only when every member is kept.
func keptGroups(j *job, m *heifMeta, keep map[uint32]bool) []heifGroup {
	var out []heifGroup
	for _, g := range m.groups {
		ok := true
		for _, id := range g.members {
			ok = ok && keep[id]
		}
		if ok {
			out = append(out, g)
		} else {
			j.remove(KindStructure, "entity group "+g.typ+" with a removed member", 1)
		}
	}
	return out
}
