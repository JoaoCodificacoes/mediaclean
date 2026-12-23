package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// ASF (Advanced Systems Format) holds Windows Media video (WMV), audio (WMA)
// and the files they are stored in. The cleaner keeps the stream properties and
// the packet payloads, which decoders need, and drops every other object by
// name. Data packets keep their size; only their padding is zeroed. Objects
// after the data (index objects) are dropped.

// asfObjectNames lists the object GUIDs the cleaner knows, as stored in files.
var asfObjectNames = []struct {
	guid [16]byte
	name string
}{
	{[16]byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}, "header"},
	{[16]byte{0x36, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}, "data"},
	{[16]byte{0xA1, 0xDC, 0xAB, 0x8C, 0x47, 0xA9, 0xCF, 0x11, 0x8E, 0xE4, 0x00, 0xC0, 0x0C, 0x20, 0x53, 0x65}, "file properties"},
	{[16]byte{0x91, 0x07, 0xDC, 0xB7, 0xB7, 0xA9, 0xCF, 0x11, 0x8E, 0xE6, 0x00, 0xC0, 0x0C, 0x20, 0x53, 0x65}, "stream properties"},
	{[16]byte{0xB5, 0x03, 0xBF, 0x5F, 0x2E, 0xA9, 0xCF, 0x11, 0x8E, 0xE3, 0x00, 0xC0, 0x0C, 0x20, 0x53, 0x65}, "header extension"},
	{[16]byte{0x33, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}, "content description"},
	{[16]byte{0x40, 0xA4, 0xD0, 0xD2, 0x07, 0xE3, 0xD2, 0x11, 0x97, 0xF0, 0x00, 0xA0, 0xC9, 0x5E, 0xA8, 0x50}, "extended content description"},
	{[16]byte{0x40, 0x52, 0xD1, 0x86, 0x1D, 0x31, 0xD0, 0x11, 0xA3, 0xA4, 0x00, 0xA0, 0xC9, 0x03, 0x48, 0xF6}, "codec list"},
	{[16]byte{0x74, 0xD4, 0x06, 0x18, 0xDF, 0xCA, 0x09, 0x45, 0xA4, 0xBA, 0x9A, 0xAB, 0xCB, 0x96, 0xAA, 0xE8}, "padding"},
	{[16]byte{0xFA, 0xB3, 0x11, 0x22, 0x23, 0xBD, 0xD2, 0x11, 0xB4, 0xB7, 0x00, 0xA0, 0xC9, 0x55, 0xFC, 0x6E}, "content branding"},
	{[16]byte{0xFB, 0xB3, 0x11, 0x22, 0x23, 0xBD, 0xD2, 0x11, 0xB4, 0xB7, 0x00, 0xA0, 0xC9, 0x55, 0xFC, 0x6E}, "content encryption"},
	{[16]byte{0x14, 0xE6, 0x8A, 0x29, 0x22, 0x26, 0x17, 0x4C, 0xB9, 0x35, 0xDA, 0xE0, 0x7E, 0xE9, 0x28, 0x9C}, "extended content encryption"},
	{[16]byte{0x35, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}, "error correction"},
	{[16]byte{0xEA, 0xCB, 0xF8, 0xC5, 0xAF, 0x5B, 0x77, 0x48, 0x84, 0x67, 0xAA, 0x8C, 0x44, 0xFA, 0x4C, 0xCA}, "metadata"},
	{[16]byte{0x94, 0x1C, 0x23, 0x44, 0x98, 0x94, 0xD1, 0x49, 0xA1, 0x41, 0x1D, 0x13, 0x4E, 0x45, 0x70, 0x54}, "metadata library"},
	{[16]byte{0x30, 0x1A, 0xFB, 0x1E, 0x62, 0x0B, 0xD0, 0x11, 0xA3, 0x9B, 0x00, 0xA0, 0xC9, 0x03, 0x48, 0xF6}, "script command"},
	{[16]byte{0x20, 0xDB, 0xFE, 0x4C, 0xF6, 0x75, 0xCF, 0x11, 0x9C, 0x0F, 0x00, 0xA0, 0xC9, 0x03, 0x49, 0xCB}, "marker"},
	{[16]byte{0xCB, 0xA5, 0xE6, 0x14, 0x72, 0xC6, 0x32, 0x43, 0x83, 0x99, 0xA9, 0x69, 0x52, 0x06, 0x5B, 0x5A}, "extended stream properties"},
	{[16]byte{0xCE, 0x75, 0xF8, 0x7B, 0x8D, 0x46, 0xD1, 0x11, 0x8D, 0x82, 0x00, 0x60, 0x97, 0xC9, 0xA2, 0xB2}, "language list"},
	{[16]byte{0xD3, 0x29, 0xE2, 0xD6, 0xDA, 0x35, 0xD1, 0x11, 0x90, 0x34, 0x00, 0xA0, 0xC9, 0x03, 0x49, 0xBE}, "simple index"},
	{[16]byte{0x90, 0x08, 0x00, 0x33, 0xB1, 0xE5, 0xCF, 0x11, 0x89, 0xF4, 0x00, 0xA0, 0xC9, 0x03, 0x49, 0xCB}, "index"},
}

// asfHeaderGUID is the first 16 bytes of every ASF file.
var asfHeaderGUID = [16]byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}

// asfObjectName names an object by its GUID, or "" when it is not known.
func asfObjectName(guid []byte) string {
	for _, o := range asfObjectNames {
		if bytes.Equal(guid, o.guid[:]) {
			return o.name
		}
	}
	return ""
}

// asfWidth is the byte width of a length field whose type is t (0 means absent).
func asfWidth(t int) int {
	switch t {
	case 1:
		return 1
	case 2:
		return 2
	case 3:
		return 4
	}
	return 0
}

// asfReadUint reads a little-endian field of the given width at off.
func asfReadUint(b []byte, off, width int) (uint64, bool) {
	if width <= 0 || off < 0 || off+width > len(b) {
		return 0, false
	}
	var v uint64
	for i := width - 1; i >= 0; i-- {
		v = v<<8 | uint64(b[off+i])
	}
	return v, true
}

// asfPacketPadding returns where the padding of one data packet starts. The
// packet is len(pkt) bytes long. The header is: an optional error-correction
// block (flag bit 0x80 in the first byte), the length-type byte, the property
// byte, then the optional packet length, sequence, padding length, send time
// and duration fields. The packet's data ends at the packet length when that
// field is present, else at the end of the packet; the padding is the last
// padding-length bytes of the data. Everything from the padding to the end of
// the packet is padding. The function returns that start offset.
func asfPacketPadding(pkt []byte) (int, error) {
	if len(pkt) < 1 {
		return 0, fmt.Errorf("%w: empty ASF packet", ErrMalformed)
	}
	lenPos := 0
	if pkt[0]&0x80 != 0 {
		lenPos = 1 + int(pkt[0]&0x0F)
	}
	if lenPos+2 > len(pkt) {
		return 0, fmt.Errorf("%w: ASF packet header runs past the packet", ErrMalformed)
	}
	lenFlags := pkt[lenPos]
	off := lenPos + 2
	pktLen := asfWidth(int(lenFlags>>5) & 3)
	seq := asfWidth(int(lenFlags>>1) & 3)
	pad := asfWidth(int(lenFlags>>3) & 3)
	end := len(pkt)
	if pktLen > 0 {
		v, ok := asfReadUint(pkt, off, pktLen)
		if !ok || v > uint64(len(pkt)) {
			return 0, fmt.Errorf("%w: ASF packet length is larger than the packet", ErrMalformed)
		}
		end = int(v)
		off += pktLen
	}
	off += seq
	padLen := 0
	if pad > 0 {
		v, ok := asfReadUint(pkt, off, pad)
		if !ok {
			return 0, fmt.Errorf("%w: ASF padding length runs past the packet", ErrMalformed)
		}
		padLen = int(v)
		off += pad
	}
	off += 6 // send time (4) and duration (2)
	if off > end || padLen > end-off {
		return 0, fmt.Errorf("%w: ASF padding runs past the packet", ErrMalformed)
	}
	return end - padLen, nil
}

// cleanASF rewrites an ASF file. The header keeps the file properties (with the
// file ID and creation date zeroed), stream properties and an empty header
// extension. The data object keeps its packets with their padding zeroed.
// Objects after the data are dropped.
func cleanASF(j *job, data []byte) ([]byte, error) {
	if len(data) < 30 || !bytes.Equal(data[:16], asfHeaderGUID[:]) {
		return nil, fmt.Errorf("%w: missing ASF header object", ErrMalformed)
	}
	hsize, ok := asfReadUint(data, 16, 8)
	if !ok || hsize < 30 || hsize > uint64(len(data)) {
		return nil, fmt.Errorf("%w: ASF header size", ErrMalformed)
	}
	hdr := data[:hsize]
	count, _ := asfReadUint(hdr, 24, 4)
	if hdr[28] != 1 || hdr[29] != 2 {
		return nil, fmt.Errorf("%w: ASF header reserved bytes", ErrMalformed)
	}
	var kids [][]byte
	propsIdx := -1
	maxPkt := 0
	p := 30
	for i := uint64(0); i < count; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if p+24 > len(hdr) {
			return nil, fmt.Errorf("%w: ASF header object runs past the header", ErrMalformed)
		}
		size, _ := asfReadUint(hdr, p+16, 8)
		if size < 24 || size > uint64(len(hdr)-p) {
			return nil, fmt.Errorf("%w: ASF object size", ErrMalformed)
		}
		obj := append([]byte(nil), hdr[p:p+int(size)]...)
		p += int(size)
		name := asfObjectName(obj[:16])
		switch name {
		case "file properties":
			if len(obj) < 104 {
				return nil, fmt.Errorf("%w: ASF file properties too short", ErrMalformed)
			}
			m, _ := asfReadUint(obj, 96, 4)
			maxPkt = int(m)
			copy(obj[24:40], make([]byte, 16))
			copy(obj[48:56], make([]byte, 8))
			propsIdx = len(kids)
			j.remove(KindDates, "ASF file properties: creation date", 1)
			j.remove(KindProvenance, "ASF file properties: file ID", 1)
		case "stream properties":
			j.keep(KindStructure, "ASF stream properties (codec parameters)", 1)
		case "header extension":
			ext, err := asfHeaderExtension(j, obj)
			if err != nil {
				return nil, err
			}
			obj = ext
		case "error correction":
			j.keep(KindStructure, "ASF error correction object", 1)
		case "content encryption", "extended content encryption":
			return nil, fmt.Errorf("%w: ASF %s object", ErrEncrypted, name)
		case "content description":
			j.remove(KindTags, "ASF content description (title, author, copyright, description, rating)", 1)
			continue
		case "extended content description":
			j.remove(KindTags, "ASF extended content description (attributes)", 1)
			continue
		case "codec list":
			j.remove(KindSoftware, "ASF codec list (codec names and descriptions)", 1)
			continue
		case "padding":
			j.remove(KindPadding, "ASF padding object", 1)
			continue
		case "content branding":
			j.remove(KindTags, "ASF content branding (banner image, URLs, copyright text)", 1)
			continue
		default:
			j.remove(KindUnknownBlock, "ASF header object "+asfNameOrGUID(name, obj[:16]), 1)
			continue
		}
		kids = append(kids, obj)
	}
	if p != len(hdr) {
		return nil, fmt.Errorf("%w: ASF header objects do not fill the header", ErrMalformed)
	}
	if propsIdx < 0 || maxPkt <= 0 {
		return nil, fmt.Errorf("%w: ASF file properties missing or packet size zero", ErrMalformed)
	}
	dataObj, err := asfDataObject(j, data, int(hsize), maxPkt)
	if err != nil {
		return nil, err
	}
	tail := data[int(hsize)+len(dataObj):]
	asfDropTail(j, tail)

	total := 30
	for _, k := range kids {
		total += len(k)
	}
	out := make([]byte, 0, total+len(dataObj))
	out = append(out, hdr[:16]...)
	out = binary.LittleEndian.AppendUint64(out, uint64(total))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(kids)))
	out = append(out, hdr[28:30]...)
	binary.LittleEndian.PutUint64(kids[propsIdx][40:48], uint64(total+len(dataObj)))
	for _, k := range kids {
		out = append(out, k...)
	}
	return append(out, dataObj...), nil
}

// asfNameOrGUID names an object for a finding: its known name, or its GUID.
func asfNameOrGUID(name string, guid []byte) string {
	if name != "" {
		return name
	}
	return fmt.Sprintf("%x", guid)
}

// asfHeaderExtension rebuilds a header extension object. Its children are
// dropped by name, except extended stream properties objects that embed a stream
// properties object: the embedded object holds the codec parameters a decoder
// needs, so it is kept along with the fixed fields of its parent. Stream names,
// payload system entries and the other children are dropped and reported.
// Encryption inside it is refused.
func asfHeaderExtension(j *job, obj []byte) ([]byte, error) {
	if len(obj) < 46 {
		return nil, fmt.Errorf("%w: ASF header extension too short", ErrMalformed)
	}
	n, _ := asfReadUint(obj, 42, 4)
	if uint64(len(obj)-46) != n {
		return nil, fmt.Errorf("%w: ASF header extension size", ErrMalformed)
	}
	body := obj[46:]
	var kept []byte
	for p := 0; p < len(body); {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if p+24 > len(body) {
			return nil, fmt.Errorf("%w: ASF header extension object runs past the extension", ErrMalformed)
		}
		size, _ := asfReadUint(body, p+16, 8)
		if size < 24 || size > uint64(len(body)-p) {
			return nil, fmt.Errorf("%w: ASF header extension object size", ErrMalformed)
		}
		child := body[p : p+int(size)]
		name := asfObjectName(child[:16])
		switch name {
		case "content encryption", "extended content encryption":
			return nil, fmt.Errorf("%w: ASF %s object", ErrEncrypted, name)
		case "extended stream properties":
			k, err := asfExtendedStream(j, child)
			if err != nil {
				return nil, err
			}
			kept = append(kept, k...)
		case "metadata", "metadata library", "extended content description":
			j.remove(KindTags, "ASF header extension: "+name, 1)
		case "script command", "marker":
			j.remove(KindScript, "ASF header extension: "+name, 1)
		case "padding":
			j.remove(KindPadding, "ASF header extension: padding", 1)
		case "language list":
			j.remove(KindStructure, "ASF header extension: language list", 1)
		default:
			j.remove(KindUnknownBlock, "ASF header extension object "+asfNameOrGUID(name, child[:16]), 1)
		}
		p += int(size)
	}
	out := append([]byte(nil), obj[:46]...)
	binary.LittleEndian.PutUint64(out[16:24], uint64(46+len(kept)))
	binary.LittleEndian.PutUint32(out[42:46], uint32(len(kept)))
	return append(out, kept...), nil
}

// asfExtendedStream returns the extended stream properties object with its
// stream names and payload system entries removed, followed by the embedded
// stream properties object. It returns nothing when there is no embedded object,
// since the extended object alone describes no codec.
func asfExtendedStream(j *job, child []byte) ([]byte, error) {
	if len(child) < 88 {
		return nil, fmt.Errorf("%w: ASF extended stream properties too short", ErrMalformed)
	}
	names, _ := asfReadUint(child, 84, 2)
	payloads, _ := asfReadUint(child, 86, 2)
	pos := 88
	for i := uint64(0); i < names; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		l, ok := asfReadUint(child, pos+2, 2)
		if !ok {
			return nil, fmt.Errorf("%w: ASF stream name runs past the object", ErrMalformed)
		}
		pos += 4 + int(l)
	}
	for i := uint64(0); i < payloads; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		l, ok := asfReadUint(child, pos+18, 4)
		if !ok {
			return nil, fmt.Errorf("%w: ASF payload system runs past the object", ErrMalformed)
		}
		pos += 22 + int(l)
	}
	if pos > len(child) {
		return nil, fmt.Errorf("%w: ASF extended stream properties overrun", ErrMalformed)
	}
	if names > 0 {
		j.remove(KindTags, "ASF extended stream properties: stream names", int(names))
	}
	if payloads > 0 {
		j.remove(KindStructure, "ASF extended stream properties: payload systems", int(payloads))
	}
	rest := child[pos:]
	if len(rest) < 24 || asfObjectName(rest[:16]) != "stream properties" {
		j.remove(KindStructure, "ASF extended stream properties without a stream object", 1)
		return nil, nil
	}
	embSize, _ := asfReadUint(rest, 16, 8)
	if embSize != uint64(len(rest)) {
		return nil, fmt.Errorf("%w: ASF embedded stream properties size", ErrMalformed)
	}
	out := append([]byte(nil), child[:88]...)
	binary.LittleEndian.PutUint16(out[84:86], 0)
	binary.LittleEndian.PutUint16(out[86:88], 0)
	binary.LittleEndian.PutUint64(out[16:24], uint64(88+len(rest)))
	out = append(out, rest...)
	j.keep(KindStructure, "ASF stream properties embedded in extended stream properties", 1)
	return out, nil
}

// asfDataObject checks the data object at off and returns a copy with its file
// ID zeroed and the padding of every packet zeroed. The data object must fit in
// the file, and its packets must be whole.
func asfDataObject(j *job, data []byte, off int, maxPkt int) ([]byte, error) {
	if off+50 > len(data) || !bytes.Equal(data[off:off+16], asfObjectGUID("data")) {
		return nil, fmt.Errorf("%w: ASF data object missing", ErrMalformed)
	}
	size, _ := asfReadUint(data, off+16, 8)
	if size < 50 || size > uint64(len(data)-off) {
		return nil, fmt.Errorf("%w: ASF data object runs past the file (truncated)", ErrMalformed)
	}
	obj := append([]byte(nil), data[off:off+int(size)]...)
	region := len(obj) - 50
	if region%maxPkt != 0 {
		return nil, fmt.Errorf("%w: ASF data is not a whole number of packets", ErrMalformed)
	}
	copy(obj[24:40], make([]byte, 16))
	j.remove(KindProvenance, "ASF data object: file ID", 1)
	zeroed, packets := 0, 0
	for p := 50; p < len(obj); p += maxPkt {
		if err := j.tick(); err != nil {
			return nil, err
		}
		pkt := obj[p : p+maxPkt]
		start, err := asfPacketPadding(pkt)
		if err != nil {
			return nil, err
		}
		packets++
		for i := start; i < len(pkt); i++ {
			if pkt[i] != 0 {
				zeroed++
				pkt[i] = 0
			}
		}
	}
	if zeroed > 0 {
		j.remove(KindPadding, fmt.Sprintf("ASF data packet padding (%d packets)", packets), zeroed)
	}
	return obj, nil
}

// asfObjectGUID returns the stored GUID of a known object name.
func asfObjectGUID(name string) []byte {
	for _, o := range asfObjectNames {
		if o.name == name {
			return o.guid[:]
		}
	}
	return nil
}

// asfDropTail reports the objects after the data, which are dropped. Index
// objects are the normal case; anything else is listed too.
func asfDropTail(j *job, tail []byte) {
	p := 0
	for p+24 <= len(tail) {
		size, _ := asfReadUint(tail, p+16, 8)
		if size < 24 || size > uint64(len(tail)-p) {
			break
		}
		name := asfObjectName(tail[p : p+16])
		if name == "" {
			name = "unknown"
		}
		j.remove(KindStructure, "ASF object after the data: "+name, 1)
		p += int(size)
	}
	if p < len(tail) {
		j.remove(KindTrailing, "ASF bytes after the data", len(tail)-p)
	}
}

// detectASF accepts a file that starts with the ASF header object.
func detectASF(data []byte) bool {
	return bytes.HasPrefix(data, asfHeaderGUID[:])
}
