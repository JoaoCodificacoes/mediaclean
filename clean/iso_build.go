package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// The box builders copy the allow-listed boxes of a moov byte for byte and
// rebuild only what must change: creation and modification times are cleared,
// chunk offset tables are rewritten, and everything not on the allow-list is
// removed and reported.

// buildMoov writes the moov box. Tracks not in tracks (the removed ones) are
// dropped. offs holds the new absolute chunk offsets of each kept track, in the
// same order as tracks; nil keeps the offset tables as they are (fragmented
// files, whose sample tables are empty).
func buildMoov(j *job, data []byte, moov isoBox, tracks []*isoTrack, offs [][]uint64) ([]byte, error) {
	kids, err := parseBoxes(j, data, moov.start+moov.hdr, moov.end, 1)
	if err != nil {
		return nil, err
	}
	index := make(map[int]int, len(tracks))
	keptIDs := make(map[uint32]bool, len(tracks))
	for i, t := range tracks {
		index[t.box.start] = i
		keptIDs[t.id] = true
	}
	var payload []byte
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return nil, err
		}
		switch k.typ {
		case "mvhd":
			payload = appendBox(payload, "mvhd", zeroTimes(j, k.payload(data), "mvhd"))
		case "trak":
			i, ok := index[k.start]
			if !ok {
				continue // a removed track; its finding is already in the report
			}
			var o []uint64
			if offs != nil {
				o = offs[i]
			}
			tb, err := buildTrak(j, data, k, tracks[i], o, keptIDs)
			if err != nil {
				return nil, err
			}
			payload = appendBox(payload, "trak", tb)
		case "mvex", "iods":
			payload = append(payload, data[k.start:k.end]...)
		case "udta":
			removeChildren(j, data, k, "moov user data")
		case "meta":
			j.remove(KindProvenance, "moov metadata box", 1)
		default:
			j.remove(KindUnknownBlock, "moov child "+k.typ, 1)
		}
	}
	return appendBox(nil, "moov", payload), nil
}

// buildTrak writes one kept trak box.
func buildTrak(j *job, data []byte, trak isoBox, t *isoTrack, offs []uint64, keptIDs map[uint32]bool) ([]byte, error) {
	kids, err := parseBoxes(j, data, trak.start+trak.hdr, trak.end, 2)
	if err != nil {
		return nil, err
	}
	var payload []byte
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return nil, err
		}
		switch k.typ {
		case "tkhd":
			payload = appendBox(payload, "tkhd", zeroTimes(j, k.payload(data), "tkhd"))
		case "edts":
			payload = append(payload, data[k.start:k.end]...)
		case "tref":
			tr, err := buildTref(j, data, k, keptIDs)
			if err != nil {
				return nil, err
			}
			payload = append(payload, tr...)
		case "mdia":
			mb, err := buildMdia(j, data, k, offs)
			if err != nil {
				return nil, err
			}
			payload = appendBox(payload, "mdia", mb)
		case "udta":
			if ub := trackUDTA(j, data, k); len(ub) > 0 {
				payload = appendBox(payload, "udta", ub)
			}
		case "tapt":
			if ab := trackAperture(j, data, k); len(ab) > 0 {
				payload = appendBox(payload, "tapt", ab)
			}
		case "meta":
			j.remove(KindProvenance, "track metadata box", 1)
		default:
			j.remove(KindUnknownBlock, "track child "+k.typ, 1)
		}
	}
	return payload, nil
}

// buildMdia writes the media box of a kept track.
func buildMdia(j *job, data []byte, mdia isoBox, offs []uint64) ([]byte, error) {
	kids, err := parseBoxes(j, data, mdia.start+mdia.hdr, mdia.end, 3)
	if err != nil {
		return nil, err
	}
	var payload []byte
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return nil, err
		}
		switch k.typ {
		case "mdhd":
			payload = appendBox(payload, "mdhd", zeroTimes(j, k.payload(data), "mdhd"))
		case "hdlr":
			payload = append(payload, handlerBox(j, data, k)...)
		case "elng":
			payload = append(payload, data[k.start:k.end]...)
		case "minf":
			mb, err := buildMinf(j, data, k, offs, handlerOf(data, kids))
			if err != nil {
				return nil, err
			}
			payload = appendBox(payload, "minf", mb)
		default:
			j.remove(KindUnknownBlock, "media child "+k.typ, 1)
		}
	}
	return payload, nil
}

// buildMinf writes the media information box. Header boxes and data references
// are kept; the sample table is rebuilt.
func buildMinf(j *job, data []byte, minf isoBox, offs []uint64, handler string) ([]byte, error) {
	kids, err := parseBoxes(j, data, minf.start+minf.hdr, minf.end, 4)
	if err != nil {
		return nil, err
	}
	var payload []byte
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return nil, err
		}
		switch k.typ {
		case "stbl":
			sb, err := buildStbl(j, data, k, offs, handler)
			if err != nil {
				return nil, err
			}
			payload = appendBox(payload, "stbl", sb)
		case "hdlr":
			payload = append(payload, handlerBox(j, data, k)...)
		case "vmhd", "smhd", "hmhd", "nmhd", "gmhd", "dinf":
			payload = append(payload, data[k.start:k.end]...)
		default:
			j.remove(KindUnknownBlock, "media information child "+k.typ, 1)
		}
	}
	return payload, nil
}

// stblKeep lists the sample-table boxes copied unchanged. Their content holds
// sample timing, sizes and sync points, not hidden data. Unknown boxes are
// removed.
var stblKeep = map[string]bool{
	"stsd": true, "stts": true, "ctts": true, "stss": true, "stsc": true,
	"stsz": true, "stz2": true, "sdtp": true, "sbgp": true, "sgpd": true,
	"subs": true, "stsh": true, "padb": true, "cslg": true, "saiz": true,
	"saio": true, "stdp": true,
}

// buildStbl writes the sample table. The chunk offset table (stco or co64) is
// replaced with the new offsets, keeping its box type and entry width.
func buildStbl(j *job, data []byte, stbl isoBox, offs []uint64, handler string) ([]byte, error) {
	kids, err := parseBoxes(j, data, stbl.start+stbl.hdr, stbl.end, 5)
	if err != nil {
		return nil, err
	}
	var payload []byte
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return nil, err
		}
		switch {
		case k.typ == "stco" || k.typ == "co64":
			if offs == nil {
				payload = append(payload, data[k.start:k.end]...)
				continue
			}
			table, err := rebuildOffsetTable(j, k, data, offs)
			if err != nil {
				return nil, err
			}
			payload = appendBox(payload, k.typ, table)
		case k.typ == "stsd":
			sd, err := sampleDescriptionBox(j, data, k, handler)
			if err != nil {
				return nil, err
			}
			payload = append(payload, sd...)
		case stblKeep[k.typ]:
			payload = append(payload, data[k.start:k.end]...)
		default:
			j.remove(KindUnknownBlock, "sample table child "+k.typ, 1)
		}
	}
	return payload, nil
}

// rebuildOffsetTable writes a stco or co64 payload with new offsets. The entry
// count must match the old table, so the box keeps its size and the moov keeps
// its length between the two layout passes.
func rebuildOffsetTable(j *job, k isoBox, data []byte, offs []uint64) ([]byte, error) {
	old := k.payload(data)
	width := 4
	if k.typ == "co64" {
		width = 8
	}
	if len(old) < 8 {
		return nil, fmt.Errorf("%w: short %s", ErrMalformed, k.typ)
	}
	n := int(be32(old, 4))
	if n != len(offs) {
		return nil, fmt.Errorf("internal error: %s has %d entries, plan has %d", k.typ, n, len(offs))
	}
	out := make([]byte, 0, 8+n*width)
	out = append(out, old[:8]...)
	for _, v := range offs {
		if width == 4 {
			if v > 0xFFFFFFFF {
				return nil, fmt.Errorf("%w: chunk offset does not fit stco", ErrLimit)
			}
			out = appendBE32(out, uint32(v))
		} else {
			out = appendBE64(out, v)
		}
	}
	return out, nil
}

// zeroTimes clears the creation and modification times of an mvhd, tkhd or
// mdhd payload. Version 0 stores them in 32 bits, version 1 in 64 bits. The
// box keeps its size. It reports the change only when a time was set.
// handlerBox copies an hdlr box and zeroes its component manufacturer field
// (the four bytes after the handler type). That field names the muxer or
// vendor that wrote the track, and no decoder reads it.
func handlerBox(j *job, data []byte, k isoBox) []byte {
	out := append([]byte(nil), data[k.start:k.end]...)
	at := k.hdr + 12
	if at+4 > len(out) {
		return out
	}
	if out[at]|out[at+1]|out[at+2]|out[at+3] != 0 {
		j.remove(KindProvenance, "hdlr component manufacturer field", 1)
	}
	out[at], out[at+1], out[at+2], out[at+3] = 0, 0, 0, 0
	// The name after the component fields is a display string (for example the
	// track's handler name). Players select tracks by the handler type, not by it.
	name := at + 12
	if name < len(out) && !allZero(out[name:]) {
		j.remove(KindProvenance, "hdlr handler name", 1)
		clear(out[name:])
	}
	return out
}

// allZero reports whether every byte of b is zero.
func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// sampleDescriptionBox copies an stsd box and clears the fields that name the
// encoder or the vendor, which no decoder needs:
//   - bytes 12..16 of each sample entry's payload, the QuickTime vendor code
//     (zero in plain ISO files, where those bytes are reserved);
//   - in an AMR decoder-configuration box (damr) inside an entry, the vendor code
//     and the decoder version.
//
// A sound description is rebuilt, because its wave box is parsed by allow-list
// (see rebuildSoundEntry). Other entries keep their lengths.
func sampleDescriptionBox(j *job, data []byte, k isoBox, handler string) ([]byte, error) {
	if k.hdr != 8 {
		return nil, fmt.Errorf("%w: sample description with a 64-bit size", ErrUnsupported)
	}
	if k.end-k.start < 16 {
		return nil, fmt.Errorf("%w: short stsd", ErrMalformed)
	}
	out := append([]byte(nil), data[k.start:k.start+16]...)
	count := int(be32(data, k.start+12))
	pos := k.start + 16
	for n := 0; n < count; n++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos+8 > k.end {
			return nil, fmt.Errorf("%w: stsd entry runs past the box", ErrMalformed)
		}
		size := int(be32(data, pos))
		if size < 8 || size > k.end-pos {
			return nil, fmt.Errorf("%w: stsd entry size is wrong", ErrMalformed)
		}
		entry := append([]byte(nil), data[pos:pos+size]...)
		if len(entry) >= 8+16 {
			clearVendor(j, entry[8+12:8+16], "sample entry vendor code")
		}
		clearAMRVendor(j, entry)
		if handler == "vide" && len(entry) >= 86 {
			if err := clearVisualEncoder(j, entry); err != nil {
				return nil, err
			}
		}
		if handler == "soun" {
			rebuilt, err := rebuildSoundEntry(j, entry)
			if err != nil {
				return nil, err
			}
			entry = rebuilt
		}
		out = append(out, entry...)
		pos += size
	}
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	return out, nil
}

// handlerOf returns the handler type of a media box's hdlr child, or "".
func handlerOf(data []byte, mdiaKids []isoBox) string {
	hdlr, ok := findBox(mdiaKids, "hdlr")
	if !ok {
		return ""
	}
	hp := hdlr.payload(data)
	if len(hp) < 12 {
		return ""
	}
	return string(hp[8:12])
}

// clearVendor zeroes a four-byte vendor field and reports it when it held a value.
func clearVendor(j *job, field []byte, what string) {
	if field[0]|field[1]|field[2]|field[3] != 0 {
		j.remove(KindProvenance, what, 1)
	}
	field[0], field[1], field[2], field[3] = 0, 0, 0, 0
}

// clearAMRVendor zeroes the vendor code and decoder version of a damr box found
// inside one sample entry.
func clearAMRVendor(j *job, entry []byte) {
	for i := 12; i+4 <= len(entry); i++ {
		if string(entry[i:i+4]) != "damr" {
			continue
		}
		size := int(be32(entry, i-4))
		start := i + 4
		if size < 8+5 || i-4+size > len(entry) {
			continue
		}
		// Payload: vendor (4 bytes), decoder_version (1 byte), then mode fields.
		if entry[start]|entry[start+1]|entry[start+2]|entry[start+3]|entry[start+4] != 0 {
			j.remove(KindEncoder, "AMR decoder config encoder vendor code and version", 1)
		}
		entry[start], entry[start+1], entry[start+2], entry[start+3], entry[start+4] = 0, 0, 0, 0, 0
	}
}

func zeroTimes(j *job, p []byte, name string) []byte {
	out := append([]byte(nil), p...)
	if len(out) < 4 {
		return out
	}
	width := 4
	if out[0] == 1 {
		width = 8
	}
	if 4+2*width > len(out) {
		return out
	}
	set := false
	for i := 4; i < 4+2*width; i++ {
		if out[i] != 0 {
			set = true
		}
		out[i] = 0
	}
	if set {
		j.remove(KindDates, name+" creation and modification times", 1)
	}
	return out
}

// trackAperture keeps the display sizes (clef, prof, enof) of a picture whose pixels
// are not square. Each is a full box of two numbers; anything else is dropped.
func trackAperture(j *job, data []byte, box isoBox) []byte {
	kids, err := parseBoxes(j, data, box.start+box.hdr, box.end, 2)
	if err != nil {
		j.remove(KindUnknownBlock, "track display aperture (unreadable, dropped)", 1)
		return nil
	}
	var keep []byte
	for _, k := range kids {
		known := k.typ == "clef" || k.typ == "prof" || k.typ == "enof"
		if !known || k.end-k.start-k.hdr != 12 {
			j.remove(KindUnknownBlock, "track display aperture item", 1)
			continue
		}
		j.keep(KindStructure, "track display aperture", 1)
		keep = append(keep, data[k.start:k.end]...)
	}
	return keep
}

// trackRole reports whether the payload of a kind box is one of the roles that DASH
// defines. Both of its fields are free text, so no other value is kept.
func trackRole(p []byte) bool {
	const scheme = "\x00\x00\x00\x00urn:mpeg:dash:role:2011\x00"
	if !bytes.HasPrefix(p, []byte(scheme)) {
		return false
	}
	switch strings.TrimSuffix(string(p[len(scheme):]), "\x00") {
	case "main", "alternate", "supplementary", "commentary", "dub", "caption", "subtitle", "sign",
		"description", "enhanced-audio-intelligibility", "emergency", "easyreader", "karaoke",
		"forced-subtitle", "metadata":
		return true
	}
	return false
}

// trackUDTA keeps the kind boxes of a track's user data. A kind box names the
// track's role (for example "main" or "commentary"), which players use to choose
// tracks. The other items are removed and listed as removeChildren does.
func trackUDTA(j *job, data []byte, box isoBox) []byte {
	kids, err := parseBoxes(j, data, box.start+box.hdr, box.end, 2)
	if err != nil {
		j.remove(KindUnknownBlock, "track user data (unreadable, dropped)", 1)
		return nil
	}
	var keep []byte
	for _, k := range kids {
		if k.typ == "kind" && trackRole(data[k.start+k.hdr:k.end]) {
			j.keep(KindStructure, "track role (kind)", 1)
			keep = append(keep, data[k.start:k.end]...)
			continue
		}
		j.remove(mediaKindForUDTA(k.typ), "track user data item", 1)
	}
	return keep
}

// removeChildren lists each child of a container box that is removed with it,
// by its kind. The kind follows the item type: GPS, device and author items are
// named in the report.
func removeChildren(j *job, data []byte, box isoBox, what string) {
	kids, err := parseBoxes(j, data, box.start+box.hdr, box.end, 2)
	if err != nil {
		j.remove(KindUnknownBlock, what+" (unreadable, dropped)", 1)
		return
	}
	for _, k := range kids {
		j.remove(mediaKindForUDTA(k.typ), what+" item", 1)
	}
}

// buildTref copies a track reference box without the references to removed
// tracks. A reference that names no kept track is dropped and reported, so no
// reference points at a track that is not in the output. A box with no
// references left is dropped.
func buildTref(j *job, data []byte, tref isoBox, keptIDs map[uint32]bool) ([]byte, error) {
	kids, err := parseBoxes(j, data, tref.start+tref.hdr, tref.end, 2)
	if err != nil {
		return nil, err
	}
	var payload []byte
	for _, r := range kids {
		if err := j.tick(); err != nil {
			return nil, err
		}
		p := r.payload(data)
		if len(p)%4 != 0 {
			return nil, fmt.Errorf("%w: track reference %q is not a list of track ids", ErrMalformed, r.typ)
		}
		var ids []byte
		dropped := 0
		for i := 0; i+4 <= len(p); i += 4 {
			if keptIDs[be32(p, i)] {
				ids = append(ids, p[i:i+4]...)
			} else {
				dropped++
			}
		}
		if dropped > 0 {
			j.remove(KindProvenance, "track reference "+r.typ+" to a removed track", dropped)
		}
		if len(ids) == 0 {
			continue
		}
		payload = appendBox(payload, r.typ, ids)
	}
	if len(payload) == 0 {
		return nil, nil
	}
	return appendBox(nil, "tref", payload), nil
}

// clearVisualEncoder clears the compressor name of a visual sample entry (32
// bytes at entry offset 50, which encoders fill with their name and version) and
// the SEI units held in its avcC or hvcC box. The entry keeps its length.
func clearVisualEncoder(j *job, entry []byte) error {
	name := entry[50:82]
	if name[0]|name[1]|name[2]|name[3]|name[4]|name[5]|name[6]|name[7] != 0 || string(name) != string(make([]byte, 32)) {
		j.remove(KindEncoder, "sample entry compressor name", 1)
	}
	for i := range name {
		name[i] = 0
	}
	c := codecForEntry(string(entry[4:8]))
	if c == codecNone {
		return nil
	}
	kids, err := parseBoxes(j, entry, 86, len(entry), 1)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if k.typ == "avcC" || k.typ == "hvcC" {
			if err := neutraliseParameterArrays(j, entry, k, c); err != nil {
				return err
			}
		}
	}
	return nil
}
