package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
)

// cleanHEIF cleans a still HEIC, HEIF or AVIF file. The file is rebuilt as
// ftyp, one meta box and one mdat. Only the items that display the picture are
// kept (the primary picture, its derived grids and overlays, alpha, and the HDR
// gain map), with their bytes copied from wherever iloc points. Everything else
// is dropped and listed: Exif and XMP items, C2PA manifests, thumbnails, depth
// maps and portrait mattes, and unknown items. Exif orientation is dropped
// without a transform: the picture displays as its irot/imir properties say.
//
// Image sequences (a moov box) are refused for now.
func cleanHEIF(j *job, data []byte) ([]byte, error) {
	top, end, err := heifTop(j, data)
	if err != nil {
		return nil, err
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
	if end < len(data) {
		if err := checkHEIFTrailer(data, end, m); err != nil {
			return nil, err
		}
		j.remove(KindTrailing, heifTrailerText(data[end:]), len(data)-end)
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

// heifTop reads the top-level boxes of a HEIF file. The complete file ends at
// the first box that does not parse, or at a second ftyp box, which starts an
// appended file such as a motion photo's MP4. The bytes from there on are
// trailing data when checkHEIFTrailer accepts them. Fewer than eight bytes
// after the last box are trailing data too.
func heifTop(j *job, data []byte) ([]isoBox, int, error) {
	var boxes []isoBox
	pos := 0
	for len(data)-pos >= 8 {
		if err := j.tick(); err != nil {
			return nil, 0, err
		}
		if len(boxes) > 0 && string(data[pos+4:pos+8]) == "ftyp" {
			break
		}
		size := uint64(be32(data, pos))
		hdr := 8
		switch size {
		case 1:
			if len(data)-pos < 16 {
				return boxes, pos, nil
			}
			size = be64(data, pos+8)
			hdr = 16
		case 0:
			size = uint64(len(data) - pos)
		}
		if size < uint64(hdr) || size > uint64(len(data)-pos) {
			break
		}
		boxes = append(boxes, isoBox{typ: string(data[pos+4 : pos+8]), start: pos, hdr: hdr, end: pos + int(size)})
		pos += int(size)
	}
	return boxes, pos, nil
}

// checkHEIFTrailer accepts the bytes after the complete file only when no
// extent of any item lies beyond the end of that file. An extent beyond it
// would mean the picture data is in the trailing bytes, so the file is refused.
func checkHEIFTrailer(data []byte, end int, m *heifMeta) error {
	for _, it := range m.items {
		if it.method != 0 {
			continue
		}
		for _, e := range it.extents {
			if e.off+e.length > uint64(end) {
				return fmt.Errorf("%w: item %d extent lies in the trailing bytes", ErrMalformed, it.id)
			}
		}
	}
	return nil
}

// heifTrailerText says what kind of trailer follows a HEIF file: an appended
// MP4 (motion photo), a Samsung SEFT marker, or other bytes.
func heifTrailerText(tail []byte) string {
	switch {
	case len(tail) >= 8 && string(tail[4:8]) == "ftyp":
		return "trailing appended file (MP4 or similar, for example a motion photo) after the last top-level box"
	case bytes.Contains(tail, []byte("SEFT")):
		return "Samsung SEFT trailer after the last top-level box"
	}
	return "bytes after the last top-level box"
}

// planHEIF chooses the items to keep: the primary item, what it derives from
// (dimg, base, prem), and auxiliary images (auxl) of kept items whose type is
// kept. A kept item of a type this cleaner cannot handle refuses the file.
func planHEIF(m *heifMeta) (map[uint32]bool, error) {
	if err := checkPrimary(m); err != nil {
		return nil, err
	}
	// The references are indexed by the item that brings the other one in, and each kept
	// item is looked at once, so a long chain of references takes linear time.
	parts, aux := map[uint32][]uint32{}, map[uint32][]uint32{}
	for _, r := range m.refs {
		switch {
		case r.typ == "dimg" || r.typ == "base" || r.typ == "prem":
			parts[r.from] = append(parts[r.from], r.to...)
		case r.typ == "auxl" && len(r.to) > 0:
			aux[r.to[0]] = append(aux[r.to[0]], r.from)
		}
	}
	keep := map[uint32]bool{m.primary: true}
	add := func(queue []uint32, id uint32) []uint32 {
		if keep[id] {
			return queue
		}
		keep[id] = true
		return append(queue, id)
	}
	for queue := []uint32{m.primary}; len(queue) > 0; {
		from := queue[0]
		queue = queue[1:]
		for _, to := range parts[from] {
			if _, ok := m.byID[to]; !ok {
				return nil, fmt.Errorf("%w: item %d refers to missing item %d", ErrMalformed, from, to)
			}
			queue = add(queue, to)
		}
		for _, id := range aux[from] {
			it := m.byID[id]
			if it != nil && kindOfHEIFItem(it.typ) != heifOther && isKeptAux(auxType(m, it)) {
				queue = add(queue, id)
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

// checkPrimary refuses a primary item that readers would not show as the
// picture. It must be a picture item, and not a thumbnail or an auxiliary image
// of another item: a thmb or auxl reference from the primary means it is that
// item's helper, and a reader shows the item the helper points at.
func checkPrimary(m *heifMeta) error {
	it := m.byID[m.primary]
	if it != nil && it.typ == "unci" {
		return fmt.Errorf("%w: primary item %d is an uncompressed image (unci), which is not supported", ErrUnsupported, m.primary)
	}
	if it == nil || kindOfHEIFItem(it.typ) == heifOther {
		typ := ""
		if it != nil {
			typ = it.typ
		}
		return fmt.Errorf("%w: primary item %d (type %q) is not a picture", ErrMalformed, m.primary, typ)
	}
	for _, r := range m.refs {
		if r.from != m.primary {
			continue
		}
		switch r.typ {
		case "thmb":
			return fmt.Errorf("%w: primary item %d is a thumbnail of item %d", ErrMalformed, m.primary, r.to[0])
		case "auxl":
			return fmt.Errorf("%w: primary item %d is an auxiliary image", ErrMalformed, m.primary)
		}
	}
	return nil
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
func itemData(j *job, m *heifMeta, data []byte, it *heifItem) ([]byte, error) {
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
		// Extents can all name the same bytes.
		if err := j.reuse(int64(e.length)); err != nil {
			return nil, err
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
// are dropped. Exif orientation is informational in HEIF and AVIF: decoders
// display a picture as its irot and imir properties say, and ignore Exif. So
// no transform is added. Where a kept picture has irot/imir that disagree with
// its Exif orientation, the disagreement is reported and the transforms stay.
func analyzeExif(j *job, data []byte, m *heifMeta, keep map[uint32]bool) error {
	described := map[uint32][]uint32{} // Exif item to the items it describes
	for _, r := range m.refs {
		if r.typ == "cdsc" {
			described[r.from] = append(described[r.from], r.to...)
		}
	}
	for _, it := range m.items {
		if it.typ != "Exif" {
			continue
		}
		payload, err := itemData(j, m, data, it)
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
		for _, to := range described[it.id] {
			if !keep[to] {
				continue
			}
			if err := checkExifOrientation(j, m, m.byID[to], want); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkExifOrientation compares the Exif orientation of a kept picture with
// its irot/imir transforms. A picture with no transforms displays as it is.
// A picture with transforms keeps them; a disagreement is reported.
func checkExifOrientation(j *job, m *heifMeta, it *heifItem, want heifXform) error {
	cur, has, _, err := itemXform(m, it)
	if err != nil {
		return err
	}
	if !has {
		return nil
	}
	if cur != want {
		j.remove(KindOrientation, fmt.Sprintf("Exif orientation disagrees with irot/imir on item %d (Exif removed, irot/imir kept)", it.id), 1)
	}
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
		raw, err := itemData(j, m, data, it)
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
		// Only an identity item has no data of its own. Anything else without
		// data, before or after filtering, has no picture, and readers may take a zero length to mean the
		// whole file.
		if len(raw) == 0 && it.typ != "iden" {
			return nil, fmt.Errorf("%w: item %d (%s) has no data", ErrMalformed, it.id, it.typ)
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
