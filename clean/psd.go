package clean

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
)

// PSD and PSB cleaner (Adobe Photoshop File Formats). The file is read section
// by section and rebuilt. Lengths are written again from the content, so a
// section that is dropped or shrunk keeps the file consistent.
//
// Kept on purpose, and listed in Kept: the header, colour mode data, the
// picture (layer channel data and the merged image) copied byte for byte, layer
// names, text layers, colour profiles under the usual rules, and the layer
// structure (names, blend modes, masks, effects, adjustments, groups).
//
// Removed and listed in Removed: thumbnails, copyright, URL, document IDs, XMP,
// Exif, IPTC, caption and version information, slices, layer comps, timeline
// metadata, annotations, linked files (their paths and embedded copies), and
// any tagged block this cleaner does not know.
//
// Refused: smart objects and placed layers (their embedded documents would need
// a recursive clean, which this version does not do), and content that does
// not parse exactly.

// psdKeepLayerKeys are the layer-level tagged blocks that keep the picture or its
// structure. Blocks not in this list or in psdKeepGlobalKeys are removed and
// reported as unknown.
var psdKeepLayerKeys = keySet([]string{
	"luni", "lyid", "lsct", "lsdk", "lclr", "lfx2", "lrFX", "lfxs", "cinf", "clbl", "infx",
	"knko", "lspf", "lnsr", "FMsk", "iOpa", "blnc", "brst", "tsly", "vmsk", "vsms", "vogk",
	"vstk", "vscg", "vsCg", "SoCo", "GdFl", "PtFl", "TySh", "Txt2", "shpa", "pxsd", "Lr16",
	"Lr32", "LMsk", "Mt16", "Mt32", "Mtrn", "Alph", "FXid", "FEid", "fxrp", "artb", "artd",
	"abdd", "sn2P", "post", "levl", "curv", "brit", "hue ", "hue2", "mixr", "nvrt", "selc",
	"phfl", "thrs", "grdm", "blwh", "expA", "Patt", "Pat2", "Pat3", "lmgm", "ffxi", "clrL",
	"vibA",
})

// psdKeepGlobalKeys are the document-level tagged blocks kept. Layer-level keys
// are accepted at the document level too, because Photoshop writes some there.
var psdKeepGlobalKeys = keySet([]string{
	"Patt", "Pat2", "Pat3", "Lr16", "Lr32", "lmgm", "artb", "artd", "abdd", "GdFl", "pxsd",
	"sn2P", "FMsk", "Mt16", "Mt32", "Mtrn", "Alph", "LMsk", "lyid", "lfx2", "lrFX", "lfxs",
	"vmsk", "vstk", "vogk", "vscg", "vsCg", "tsly", "brst", "blnc", "iOpa", "levl", "curv",
	"brit", "hue ", "hue2", "mixr", "nvrt", "selc", "phfl", "thrs", "grdm", "blwh", "post",
	"expA", "ffxi", "FXid", "FEid", "fxrp", "shpa", "knko", "infx", "lsct", "lsdk", "lclr",
	"cinf", "clbl", "lspf", "lnsr", "SoCo", "PtFl", "Txt2", "TySh", "luni",
})

// psdLinkedKeys are the linked-file blocks. They name files and paths and may
// carry an embedded copy of a file, so they are removed and reported.
var psdLinkedKeys = keySet([]string{"lnkD", "lnk2", "lnk3", "lnkE"})

// psdRefusedKeys are smart objects and placed layers. Their embedded documents
// would need the same clean, applied recursively, so the file is refused.
var psdRefusedKeys = keySet([]string{"SoLd", "PlLd", "SoLE", "CgEd"})

// psdBigKeys are the tagged blocks whose length is 8 bytes in a PSB file. The
// list is the one the reference reader (psd-tools) uses for PSB.
var psdBigKeys = keySet([]string{
	"LMsk", "Lr16", "Lr32", "Layr", "Mt16", "Mt32", "Mtrn", "Alph", "FMsk", "lnk2", "lnk3",
	"lnkE", "FXid", "FEid", "FELS", "PxSD", "pths", "extd", "extn", "cinf", "artd",
})

// psdHeader is the file header.
type psdHeader struct {
	big      bool
	channels uint64
	height   uint64
	width    uint64
	depth    uint64
	mode     uint64
}

// cleanPSD rewrites a PSD or PSB file section by section.
func cleanPSD(j *job, data []byte) ([]byte, error) {
	h, err := readPSDHeader(data)
	if err != nil {
		return nil, err
	}
	pos := 26
	out := make([]byte, 0, len(data))
	out = append(out, data[:26]...)

	// Colour mode data: its length is always four bytes. Kept as it is.
	body, next, err := psdSection(data, pos, 4)
	if err != nil {
		return nil, err
	}
	out = binary.BigEndian.AppendUint32(out, uint32(len(body)))
	out = append(out, body...)
	pos = next

	// Image resources: four-byte length, then resource blocks.
	body, next, err = psdSection(data, pos, 4)
	if err != nil {
		return nil, err
	}
	res, err := cleanPSDResources(j, body)
	if err != nil {
		return nil, err
	}
	out = binary.BigEndian.AppendUint32(out, uint32(len(res)))
	out = append(out, res...)
	pos = next

	// Layer and mask information: length of four or eight bytes (PSB).
	lenSize := 4
	if h.big {
		lenSize = 8
	}
	body, next, err = psdSection(data, pos, lenSize)
	if err != nil {
		return nil, err
	}
	lm, err := cleanPSDLayerMask(j, body, h)
	if err != nil {
		return nil, err
	}
	out = appendPSDLen(out, len(lm), h.big)
	out = append(out, lm...)
	pos = next

	// Merged image: the last section. Bytes after it are not part of the file.
	img, err := cleanPSDImage(j, data[pos:], h)
	if err != nil {
		return nil, err
	}
	return append(out, img...), nil
}

// readPSDHeader checks the 26-byte header and returns its fields.
func readPSDHeader(data []byte) (psdHeader, error) {
	var h psdHeader
	if len(data) < 26 || string(data[0:4]) != "8BPS" {
		return h, fmt.Errorf("%w: PSD header is truncated", ErrMalformed)
	}
	switch binary.BigEndian.Uint16(data[4:6]) {
	case 1:
	case 2:
		h.big = true
	default:
		return h, fmt.Errorf("%w: PSD version is not 1 or 2", ErrUnsupported)
	}
	h.channels = uint64(binary.BigEndian.Uint16(data[12:14]))
	h.height = uint64(binary.BigEndian.Uint32(data[14:18]))
	h.width = uint64(binary.BigEndian.Uint32(data[18:22]))
	h.depth = uint64(binary.BigEndian.Uint16(data[22:24]))
	h.mode = uint64(binary.BigEndian.Uint16(data[24:26]))
	// Limits from the specification: 56 channels, and 300,000 pixels per side
	// for PSB (30,000 for PSD, which this check accepts too).
	if h.channels < 1 || h.channels > 56 || h.width < 1 || h.height < 1 ||
		h.width > 300000 || h.height > 300000 {
		return h, fmt.Errorf("%w: PSD channel count or size is out of range", ErrMalformed)
	}
	switch h.depth {
	case 1, 8, 16, 32:
	default:
		return h, fmt.Errorf("%w: PSD bit depth %d", ErrUnsupported, h.depth)
	}
	return h, nil
}

// psdSection reads a section whose length has lenSize bytes at pos. It returns
// the section body and the offset after it. Every length is checked.
func psdSection(data []byte, pos, lenSize int) ([]byte, int, error) {
	if pos < 0 || pos > len(data)-lenSize {
		return nil, 0, fmt.Errorf("%w: section length is outside the file", ErrMalformed)
	}
	n, ok := psdLength(data[pos:pos+lenSize], lenSize)
	if !ok || n > uint64(len(data)-pos-lenSize) {
		return nil, 0, fmt.Errorf("%w: section runs past the end of the file", ErrMalformed)
	}
	start := pos + lenSize
	return data[start : start+int(n)], start + int(n), nil
}

// psdLength reads a length field of 4 or 8 bytes.
func psdLength(b []byte, size int) (uint64, bool) {
	switch size {
	case 4:
		return uint64(binary.BigEndian.Uint32(b)), true
	case 8:
		v := binary.BigEndian.Uint64(b)
		return v, v < 1<<62
	}
	return 0, false
}

// appendPSDLen appends a section length of 4 bytes (PSD) or 8 bytes (PSB).
func appendPSDLen(out []byte, n int, big bool) []byte {
	if big {
		return binary.BigEndian.AppendUint64(out, uint64(n))
	}
	return binary.BigEndian.AppendUint32(out, uint32(n))
}

// psdPascal reads a Pascal string at pos and returns its bytes with the padding
// that follows it, so the caller can copy the field as it was.
func psdPascal(b []byte, pos, pad int) (int, bool) {
	if pos < 0 || pos >= len(b) {
		return 0, false
	}
	n := int(b[pos])
	total := 1 + n
	if rem := total % pad; rem != 0 {
		total += pad - rem
	}
	if total > len(b)-pos {
		return 0, false
	}
	return pos + total, true
}

// cleanPSDResources keeps the image resource blocks on the allow-list and
// rebuilds each kept block with its length. Resource data is copied unchanged,
// except the colour profile, which goes through the usual profile rules.
func cleanPSDResources(j *job, body []byte) ([]byte, error) {
	var out []byte
	pos := 0
	for pos < len(body) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos+12 > len(body) || string(body[pos:pos+4]) != "8BIM" {
			return nil, fmt.Errorf("%w: image resource block is not 8BIM", ErrMalformed)
		}
		id := binary.BigEndian.Uint16(body[pos+4 : pos+6])
		namePos := pos + 6
		next, ok := psdPascal(body, namePos, 2)
		if !ok || next+4 > len(body) {
			return nil, fmt.Errorf("%w: image resource name runs past the end", ErrMalformed)
		}
		size := uint64(binary.BigEndian.Uint32(body[next : next+4]))
		dataStart := next + 4
		if size > uint64(len(body)-dataStart) {
			return nil, fmt.Errorf("%w: image resource %d runs past the end of its section", ErrMalformed, id)
		}
		dataEnd := dataStart + int(size)
		padded := dataEnd + int(size%2)
		if padded > len(body) {
			padded = dataEnd // a missing pad byte at the very end is tolerated
		}
		data := body[dataStart:dataEnd]
		pos = padded
		where := fmt.Sprintf("image resource %d", id)
		kept, err := psdResource(j, id, data, where)
		if err != nil {
			return nil, err
		}
		if kept == nil {
			continue
		}
		out = append(out, "8BIM"...)
		out = binary.BigEndian.AppendUint16(out, id)
		// The resource's own name is emptied, except for saved paths, whose name is the path name.
		if id >= 2000 && id <= 2997 {
			out = append(out, body[namePos:next]...)
			j.keepText(KindUserData, where+" saved path name", psdPascalText(body[namePos:next]))
		} else {
			if next-namePos > 2 {
				j.remove(KindUserData, where+" resource name", 1)
			}
			out = append(out, 0, 0)
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(kept)))
		out = append(out, kept...)
		if len(kept)%2 == 1 {
			out = append(out, 0)
		}
	}
	return out, nil
}

// psdResource decides one image resource. It returns the bytes to keep, or nil
// when the block is removed (and the removal is reported).
func psdResource(j *job, id uint16, data []byte, where string) ([]byte, error) {
	if want, ok := psdFixedSize[id]; ok {
		if len(data) < want {
			return nil, fmt.Errorf("%w: %s is shorter than its %d bytes", ErrMalformed, where, want)
		}
		if extra := len(data) - want; extra > 0 {
			j.remove(KindTrailing, where+" bytes past its fixed size", extra)
			data = data[:want]
		}
	}
	switch {
	case id == 1039: // ICC profile
		if j.opts.DropColorProfile {
			j.remove(KindColorProfile, where+" ICC profile", 1)
			return nil, nil
		}
		scrubbed, ok := scrubICC(j, data)
		if !ok {
			j.remove(KindColorProfile, where+" ICC profile that cannot be parsed", 1)
			return nil, nil
		}
		j.keep(KindColorProfile, where+" ICC profile", 1)
		return scrubbed, nil
	case id == 1033 || id == 1036: // thumbnails
		j.remove(KindThumbnail, where+" thumbnail", 1)
		return nil, nil
	case id == 1034:
		j.remove(KindAuthor, where+" copyright flag", 1)
		return nil, nil
	case id == 1035:
		j.remove(KindProvenance, where+" URL", 1)
		return nil, nil
	case id == 1040 || id == 1044:
		j.remove(KindProvenance, where+" document identifier", 1)
		return nil, nil
	case id == 1057:
		// Version information: the writer and reader names are removed, but the
		// version number and the hasRealMergedData flag stay, because readers use
		// the flag when they composite the file.
		kept, ok := psdVersionInfo(data)
		if !ok {
			// Unparseable: removed rather than kept, because the block may hold text.
			j.remove(KindSoftware, where+" version information that cannot be parsed", 1)
			return nil, nil
		}
		if len(kept) != len(data) {
			j.remove(KindSoftware, where+" writer and reader names", 1)
		}
		j.keep(KindStructure, where+" version number and merged-data flag", 1)
		return kept, nil
	case id == 1058 || id == 1059:
		j.remove(KindDevice, where+" Exif data", 1)
		return nil, nil
	case id == 1060:
		j.remove(KindXMP, where+" XMP packet", 1)
		return nil, nil
	case id == 1028:
		j.remove(KindIPTC, where+" IPTC data", 1)
		return nil, nil
	case id == 1061 || id == 1051:
		j.remove(KindComment, where+" caption", 1)
		return nil, nil
	case id == 1050 || id == 1054:
		j.remove(KindProvenance, where+" slices or URL list", 1)
		return nil, nil
	case id == 1065:
		j.remove(KindComment, where+" layer comps", 1)
		return nil, nil
	case id == 1011 || id == 1013 || id == 1016 || id == 1080 || id == 1083:
		j.remove(KindStructure, where+" print or count information", 1)
		return nil, nil
	case id == 2999 || id == 1006 || id == 1045:
		// Clipping path name (2999), alpha channel names (1006) and identifiers (1045):
		// user text, kept and listed.
		j.keepText(KindUserData, where+" name text", psdPascalText(data))
		return data, nil
	case id == 1005 || id == 1007 || id == 1024 || id == 1026 ||
		id == 1032 || id == 1037 || id == 1038 || id == 1041 || id == 1042 ||
		id == 1043 || id == 1045 || id == 1046 || id == 1047 || id == 1049 ||
		id == 1053 || id == 1062 || id == 1064 || id == 1069 || id == 1077 ||
		id == 1072 || id == 1073 || id == 1074 || id == 1075 || id == 1076 ||
		(id >= 2000 && id <= 2999):
		j.keep(KindStructure, where, 1)
		return data, nil
	}
	j.remove(KindUnknownBlock, where+" (not on the allow-list)", 1)
	return nil, nil
}

// cleanPSDLayerMask rebuilds the layer and mask information section.
func cleanPSDLayerMask(j *job, body []byte, h psdHeader) ([]byte, error) {
	if len(body) == 0 {
		return nil, nil
	}
	lenSize := 4
	if h.big {
		lenSize = 8
	}
	layerBody, next, err := psdSection(body, 0, lenSize)
	if err != nil {
		return nil, err
	}
	out := appendPSDLen(nil, 0, h.big)
	if len(layerBody) > 0 {
		lb, err := cleanPSDLayerInfo(j, layerBody, h)
		if err != nil {
			return nil, err
		}
		out = appendPSDLen(out[:0], len(lb), h.big)
		out = append(out, lb...)
	}
	pos := next
	// Global layer mask: four-byte length, not a tagged block.
	if pos+4 <= len(body) && string(body[pos:pos+4]) != "8BIM" && string(body[pos:pos+4]) != "8B64" {
		gm, after, err := psdSection(body, pos, 4)
		if err != nil {
			return nil, err
		}
		j.keep(KindStructure, "global layer mask information", 1)
		out = binary.BigEndian.AppendUint32(out, uint32(len(gm)))
		out = append(out, gm...)
		pos = after
	}
	// Zero bytes after the last block are padding, not a block. Photoshop writes
	// them, and they are reported so the report stays exact.
	if pos < len(body) && psdAllZero(body[pos:]) {
		j.remove(KindTrailing, "zero padding after the layer and mask information", len(body)-pos)
		pos = len(body)
	}
	// Document-level tagged blocks, padded to four bytes.
	for pos < len(body) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		blk, after, key, err := psdTaggedBlock(body, pos, h, true)
		if err != nil {
			return nil, err
		}
		pos = after
		if err := psdCheckBlockKey(j, key, "document"); err != nil {
			return nil, err
		}
		if psdLinkedKeys[key] && psdIsEmbedded(blk) {
			cleaned, err := psdCleanLinked(j, blk, "document "+key)
			if err != nil {
				return nil, err
			}
			blk = cleaned
		} else if psdLinkedKeys[key] || !psdKeepGlobalKeys[key] && !psdKeepLayerKeys[key] {
			psdDropBlock(j, key, "document")
			continue
		}
		out = appendPSDBlock(out, key, blk, h, true)
	}
	return out, nil
}

// psdTaggedBlock reads one tagged block at pos: signature, key, length (eight
// bytes for listed PSB keys), data and, for document-level blocks, padding to
// four bytes. It returns the data, the offset after the block and the key.
func psdTaggedBlock(body []byte, pos int, h psdHeader, global bool) ([]byte, int, string, error) {
	if pos+12 > len(body) {
		return nil, 0, "", fmt.Errorf("%w: tagged block is truncated", ErrMalformed)
	}
	sig := string(body[pos : pos+4])
	if sig != "8BIM" && sig != "8B64" {
		return nil, 0, "", fmt.Errorf("%w: tagged block signature %q", ErrMalformed, sig)
	}
	key := string(body[pos+4 : pos+8])
	lenSize := 4
	if h.big && psdBigKeys[key] {
		lenSize = 8
	}
	if pos+8+lenSize > len(body) {
		return nil, 0, "", fmt.Errorf("%w: tagged block length is truncated", ErrMalformed)
	}
	n, ok := psdLength(body[pos+8:pos+8+lenSize], lenSize)
	start := pos + 8 + lenSize
	if !ok || n > uint64(len(body)-start) {
		return nil, 0, "", fmt.Errorf("%w: tagged block %s runs past the end of its section", ErrMalformed, key)
	}
	end := start + int(n)
	after := end
	if global {
		if rem := int(n) % 4; rem != 0 {
			after = end + 4 - rem
			if after > len(body) {
				after = len(body)
			}
		}
	}
	return body[start:end], after, key, nil
}

// appendPSDBlock writes one tagged block with its length and, for document-level
// blocks, padding to four bytes.
func appendPSDBlock(out []byte, key string, data []byte, h psdHeader, global bool) []byte {
	out = append(out, "8BIM"...)
	out = append(out, key...)
	if h.big && psdBigKeys[key] {
		out = binary.BigEndian.AppendUint64(out, uint64(len(data)))
	} else {
		out = binary.BigEndian.AppendUint32(out, uint32(len(data)))
	}
	out = append(out, data...)
	if global {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// psdCheckBlockKey refuses smart objects and placed layers.
func psdCheckBlockKey(j *job, key, where string) error {
	if psdRefusedKeys[key] {
		return fmt.Errorf("%w: smart object or placed layer (%s block %s) is not cleaned in this version", ErrUnsupported, where, key)
	}
	return nil
}

// psdDropBlock reports a removed tagged block.
func psdDropBlock(j *job, key, where string) {
	if psdLinkedKeys[key] {
		j.remove(KindProvenance, where+" linked file ("+key+")", 1)
		return
	}
	if key == "shmd" {
		j.remove(KindUserData, where+" metadata and timeline ("+key+")", 1)
		return
	}
	if key == "Anno" {
		j.remove(KindComment, where+" annotations", 1)
		return
	}
	j.remove(KindUnknownBlock, where+" tagged block "+key+" (not on the allow-list)", 1)
}

// cleanPSDLayerInfo rebuilds the layer info: the layer count, every record with
// its extra data (mask, blending ranges, name and allow-listed blocks), and the
// channel image data, copied byte for byte. Its length is padded to four bytes.
func cleanPSDLayerInfo(j *job, body []byte, h psdHeader) ([]byte, error) {
	if len(body) < 2 {
		return nil, fmt.Errorf("%w: layer info is truncated", ErrMalformed)
	}
	count := int(int16(binary.BigEndian.Uint16(body[0:2])))
	n := count
	if n < 0 {
		n = -n
	}
	lenSize := 4
	if h.big {
		lenSize = 8
	}
	out := binary.BigEndian.AppendUint16(nil, uint16(count))
	pos := 2
	var chans []uint64
	var recs [][]byte
	for i := 0; i < n; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos+18 > len(body) {
			return nil, fmt.Errorf("%w: layer record %d is truncated", ErrMalformed, i+1)
		}
		nch := int(binary.BigEndian.Uint16(body[pos+16 : pos+18]))
		chInfo := pos + 18
		if nch > 56+4 || chInfo+nch*(2+lenSize) > len(body) {
			return nil, fmt.Errorf("%w: layer %d channel table is truncated", ErrMalformed, i+1)
		}
		var lens []uint64
		for c := 0; c < nch; c++ {
			at := chInfo + c*(2+lenSize)
			l, ok := psdLength(body[at+2:at+2+lenSize], lenSize)
			if !ok {
				return nil, fmt.Errorf("%w: channel length of layer %d", ErrMalformed, i+1)
			}
			lens = append(lens, l)
		}
		hdr := chInfo + nch*(2+lenSize)
		if hdr+16 > len(body) || string(body[hdr:hdr+4]) != "8BIM" {
			return nil, fmt.Errorf("%w: layer %d blend signature", ErrMalformed, i+1)
		}
		extraLen := int(binary.BigEndian.Uint32(body[hdr+12 : hdr+16]))
		if extraLen < 0 || extraLen > len(body)-(hdr+16) {
			return nil, fmt.Errorf("%w: layer %d extra data runs past the layer info", ErrMalformed, i+1)
		}
		extra := body[hdr+16 : hdr+16+extraLen]
		rec, err := cleanPSDLayerExtra(j, extra, h, i+1)
		if err != nil {
			return nil, err
		}
		// Record: rectangle, channel count, channel table, blend header, new extra length.
		var r []byte
		r = append(r, body[pos:chInfo+nch*(2+lenSize)]...)
		r = append(r, body[hdr:hdr+12]...)
		r = binary.BigEndian.AppendUint32(r, uint32(len(rec)))
		r = append(r, rec...)
		recs = append(recs, r)
		for _, l := range lens {
			chans = append(chans, l)
		}
		pos = hdr + 16 + extraLen
	}
	for _, r := range recs {
		out = append(out, r...)
	}
	// Channel image data: each channel is copied as declared.
	for _, l := range chans {
		if l > uint64(len(body)-pos) {
			return nil, fmt.Errorf("%w: channel image data runs past the layer info", ErrMalformed)
		}
		out = append(out, body[pos:pos+int(l)]...)
		pos += int(l)
	}
	// Padding after the channel data must be zero; it is written again as zeros.
	for ; pos < len(body); pos++ {
		if body[pos] != 0 {
			j.remove(KindTrailing, "bytes after the layer channel data", len(body)-pos)
			break
		}
	}
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	return out, nil
}

// cleanPSDLayerExtra rebuilds the extra data of one layer record: the mask data,
// the blending ranges and the name are copied; the additional layer blocks are
// filtered. It returns the new extra data.
func cleanPSDLayerExtra(j *job, extra []byte, h psdHeader, layer int) ([]byte, error) {
	pos := 0
	var out []byte
	for k := 0; k < 2; k++ { // layer mask data, then blending ranges
		if pos+4 > len(extra) {
			return nil, fmt.Errorf("%w: layer %d mask or blending data is truncated", ErrMalformed, layer)
		}
		n := int(binary.BigEndian.Uint32(extra[pos : pos+4]))
		if n > len(extra)-pos-4 {
			return nil, fmt.Errorf("%w: layer %d mask or blending data runs past the record", ErrMalformed, layer)
		}
		out = append(out, extra[pos:pos+4+n]...)
		pos += 4 + n
	}
	nameEnd, ok := psdPascal(extra, pos, 4)
	if !ok {
		return nil, fmt.Errorf("%w: layer %d name runs past the record", ErrMalformed, layer)
	}
	name := extra[pos:nameEnd]
	out = append(out, name...)
	pos = nameEnd
	j.keep(KindUserData, fmt.Sprintf("layer %d name (kept)", layer), 1)
	for pos < len(extra) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		blk, after, key, err := psdTaggedBlock(extra, pos, h, false)
		if err != nil {
			return nil, err
		}
		pos = after
		if err := psdCheckBlockKey(j, key, fmt.Sprintf("layer %d", layer)); err != nil {
			return nil, err
		}
		if psdLinkedKeys[key] && psdIsEmbedded(blk) {
			cleaned, err := psdCleanLinked(j, blk, fmt.Sprintf("layer %d %s", layer, key))
			if err != nil {
				return nil, err
			}
			blk = cleaned
		} else if psdLinkedKeys[key] || !psdKeepLayerKeys[key] || key == "shmd" {
			psdDropBlock(j, key, fmt.Sprintf("layer %d", layer))
			continue
		}
		if key == "TySh" || key == "Txt2" {
			j.keep(KindUserData, fmt.Sprintf("layer %d text layer (text kept)", layer), 1)
		}
		out = appendPSDBlock(out, key, blk, h, false)
	}
	return out, nil
}

// cleanPSDImage checks the merged image, the last section, and returns it. The
// data is copied unchanged. A raw or RLE image has a size that follows from the
// header, so bytes after it are removed and reported. A ZIP-compressed image has
// no length of its own, so it runs to the end of the file (see Known limits).
func cleanPSDImage(j *job, data []byte, h psdHeader) ([]byte, error) {
	if len(data) < 2 {
		return nil, fmt.Errorf("%w: merged image is missing", ErrMalformed)
	}
	comp := binary.BigEndian.Uint16(data[0:2])
	var size int
	switch comp {
	case 0: // raw, one plane per channel
		row := (h.width*h.depth + 7) / 8
		plane := row * h.height
		total := plane * h.channels
		if total > uint64(len(data)-2) {
			return nil, fmt.Errorf("%w: merged image runs past the end of the file", ErrMalformed)
		}
		size = 2 + int(total)
	case 1: // RLE: a row byte count per row and channel, then the rows
		lenSize := 2
		if h.big {
			lenSize = 4
		}
		rows := h.height * h.channels
		if rows > uint64(len(data)-2)/uint64(lenSize) {
			return nil, fmt.Errorf("%w: merged image row table runs past the end of the file", ErrMalformed)
		}
		tableEnd := 2 + int(rows)*lenSize
		var sum uint64
		for r := 0; r < int(rows); r++ {
			at := 2 + r*lenSize
			if lenSize == 2 {
				sum += uint64(binary.BigEndian.Uint16(data[at : at+2]))
			} else {
				sum += uint64(binary.BigEndian.Uint32(data[at : at+4]))
			}
		}
		if sum > uint64(len(data)-tableEnd) {
			return nil, fmt.Errorf("%w: merged image rows run past the end of the file", ErrMalformed)
		}
		size = tableEnd + int(sum)
	case 2, 3: // ZIP, with or without prediction: the stream ends where inflating ends
		size, err := psdZipEnd(j, data[2:], h)
		if err != nil {
			return nil, err
		}
		size += 2
		if trailing := len(data) - size; trailing > 0 {
			j.remove(KindTrailing, "bytes after the ZIP-compressed merged image", trailing)
		}
		j.keep(KindStructure, "merged image data copied unchanged (ZIP stream)", 1)
		return data[:size], nil
	default:
		return nil, fmt.Errorf("%w: merged image compression %d", ErrUnsupported, comp)
	}
	if trailing := len(data) - size; trailing > 0 {
		j.remove(KindTrailing, "bytes after the merged image", trailing)
	}
	j.keep(KindStructure, "merged image data copied unchanged", 1)
	return data[:size], nil
}

// psdAllZero reports whether every byte of b is zero.
func psdAllZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// psdVersionInfo rebuilds image resource 1057 with empty writer and reader names.
// Layout: version (4 bytes), hasRealMergedData (1 byte), writer name (length in
// UTF-16 units, then the units), reader name (same), file version (4 bytes).
func psdVersionInfo(data []byte) ([]byte, bool) {
	if len(data) < 5 {
		return nil, false
	}
	pos := 5
	for k := 0; k < 2; k++ {
		if pos+4 > len(data) {
			return nil, false
		}
		n := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
		if n > uint64(len(data)-pos-4)/2 {
			return nil, false
		}
		pos += 4 + int(n)*2
	}
	if pos+4 > len(data) {
		return nil, false
	}
	out := append([]byte(nil), data[:5]...)
	out = binary.BigEndian.AppendUint32(out, 0)
	out = binary.BigEndian.AppendUint32(out, 0)
	return append(out, data[pos:pos+4]...), true
}

// psdFixedRow is one fixed length: image resource id must be size bytes.
type psdFixedRow struct {
	id   uint16
	size int
}

// psdFixedRows are the fixed-size resources. Extra bytes past the size are removed.
var psdFixedRows = []psdFixedRow{
	{1005, 16}, // resolution info
	{1024, 2},  // layer state
	{1037, 4},  // global angle
	{1049, 4},  // global altitude
}

// psdFixedSize maps each fixed-size resource id to its length. Built from the rows.
var psdFixedSize = func() map[uint16]int {
	m := make(map[uint16]int, len(psdFixedRows))
	for _, r := range psdFixedRows {
		m[r.id] = r.size
	}
	return m
}()

// keepText records a kept item that holds user text. The text is in the report
// only when Options.IncludeValues is set, as for layer names.
func (j *job) keepText(kind Kind, location string, text string) {
	f := Finding{Kind: kind, Location: location, Count: 1}
	if j.opts.IncludeValues {
		f.Value = text
	}
	j.kept = addFinding(j.kept, f)
}

// psdPascalText returns the text of a Pascal string field, for the report.
func psdPascalText(field []byte) string {
	if len(field) == 0 {
		return ""
	}
	n := int(field[0])
	if n > len(field)-1 {
		n = len(field) - 1
	}
	return string(field[1 : 1+n])
}

// psdZipEnd inflates the zlib stream at the start of b and returns its length in
// bytes. The decoded size is known from the header (prediction does not change
// it), so the stream is read to that size and then to its end, which includes
// the checksum. The decoder reads one byte at a time from the reader, so the
// bytes it did not use are the ones after the stream. Decoded bytes are counted
// against the job's decompression budget and not stored.
func psdZipEnd(j *job, b []byte, h psdHeader) (int, error) {
	rowBits := h.width * h.depth
	row := (rowBits + 7) / 8
	total := row * h.height * h.channels
	if err := j.addDecompressed(int64(total)); err != nil {
		return 0, err
	}
	br := bytes.NewReader(b)
	zr, err := zlib.NewReader(br)
	if err != nil {
		return 0, fmt.Errorf("%w: merged image ZIP stream: %v", ErrMalformed, err)
	}
	if _, err := io.CopyN(io.Discard, zr, int64(total)); err != nil {
		return 0, fmt.Errorf("%w: merged image ZIP stream is shorter than the image", ErrMalformed)
	}
	if _, err := io.Copy(io.Discard, zr); err != nil {
		return 0, fmt.Errorf("%w: merged image ZIP stream does not end cleanly", ErrMalformed)
	}
	return len(b) - br.Len(), nil
}

// keySet builds a set from a list of keys. Tables are written as lists, because
// a large map literal compiles to one oversized initialiser.
func keySet[K comparable](keys []K) map[K]bool {
	m := make(map[K]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}
