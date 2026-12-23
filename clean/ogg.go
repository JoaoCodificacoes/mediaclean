package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// Ogg (RFC 3533) files are a run of pages. A logical stream ("link") starts
// with a beginning-of-stream page and ends with an end-of-stream page; a serial
// number names it, and a file may hold several links, chained one after another
// or multiplexed. Vorbis, Theora, Opus, Speex and FLAC streams begin with a
// fixed number of header packets, and their comments (or FLAC metadata blocks)
// are among them.
//
// cleanOgg rewrites the header packets of each link and re-pages them. The
// first header packet stands alone on the first page, as the codec specs ask.
// The pages after the headers keep their bytes; only their sequence number,
// serial number and CRC change. Trailing bytes after the last page are dropped
// and reported, but only once every link has ended with its EOS page.

const (
	oggHeaderLen = 27
	oggFlagCont  = 0x01
	oggFlagBOS   = 0x02
	oggFlagEOS   = 0x04
	oggMaxSeg    = 255
	oggVendor    = "mediaclean"
)

// oggCRCTable is the table for the Ogg CRC (polynomial 0x04C11DB7, not reflected).
var oggCRCTable = func() [256]uint32 {
	var t [256]uint32
	for i := range t {
		r := uint32(i) << 24
		for k := 0; k < 8; k++ {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04C11DB7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return t
}()

// oggCRC computes the checksum of a page whose checksum field is zero.
func oggCRC(page []byte) uint32 {
	var crc uint32
	for _, b := range page {
		crc = crc<<8 ^ oggCRCTable[byte(crc>>24)^b]
	}
	return crc
}

// oggPage is one page. segs and body are copies, so they can be changed.
type oggPage struct {
	flags   byte
	granule uint64
	serial  uint32
	seq     uint32
	segs    []byte
	body    []byte
}

// oggPacket is one packet of a link. It starts on page `page` at segment seg0
// and ends on page endPage at segment seg1. data is its payload.
type oggPacket struct {
	data          []byte
	page, seg0    int
	endPage, seg1 int
}

// oggLink is one logical stream: its first page, and its packets in order.
type oggLink struct {
	serial  uint32
	first   int
	packets []oggPacket
}

// oggParsePage reads one page from the start of b, checking its CRC, and
// returns the page and its length in bytes.
func oggParsePage(b []byte) (oggPage, int, error) {
	if len(b) < oggHeaderLen || string(b[:4]) != "OggS" {
		return oggPage{}, 0, fmt.Errorf("%w: bytes between Ogg pages", ErrMalformed)
	}
	if b[4] != 0 {
		return oggPage{}, 0, fmt.Errorf("%w: Ogg stream structure version %d", ErrUnsupported, b[4])
	}
	n := int(b[26])
	if oggHeaderLen+n > len(b) {
		return oggPage{}, 0, fmt.Errorf("%w: Ogg segment table runs past the file", ErrMalformed)
	}
	segs := b[oggHeaderLen : oggHeaderLen+n]
	bodyLen := 0
	for _, s := range segs {
		bodyLen += int(s)
	}
	total := oggHeaderLen + n + bodyLen
	if total > len(b) {
		return oggPage{}, 0, fmt.Errorf("%w: Ogg page body runs past the file", ErrMalformed)
	}
	page := b[:total]
	probe := append([]byte(nil), page...)
	for i := 22; i < 26; i++ {
		probe[i] = 0
	}
	if oggCRC(probe) != binary.LittleEndian.Uint32(page[22:]) {
		return oggPage{}, 0, fmt.Errorf("%w: Ogg page checksum does not match", ErrMalformed)
	}
	return oggPage{
		flags:   page[5],
		granule: binary.LittleEndian.Uint64(page[6:]),
		serial:  binary.LittleEndian.Uint32(page[14:]),
		seq:     binary.LittleEndian.Uint32(page[18:]),
		segs:    append([]byte(nil), segs...),
		body:    append([]byte(nil), page[oggHeaderLen+n:]...),
	}, total, nil
}

// oggReadPages reads the pages of the file. Bytes that are not a page are an
// error, unless every link seen so far has ended with its EOS page: then the
// rest of the file is trailing data. The number of trailing bytes is returned.
func oggReadPages(j *job, data []byte) ([]oggPage, int, error) {
	var pages []oggPage
	ended := map[uint32]bool{}
	for off := 0; off < len(data); {
		if err := j.tick(); err != nil {
			return nil, 0, err
		}
		pg, n, err := oggParsePage(data[off:])
		if err != nil {
			if len(pages) > 0 && oggAllEnded(ended) {
				return pages, len(data) - off, nil
			}
			return nil, 0, err
		}
		ended[pg.serial] = pg.flags&oggFlagEOS != 0
		pages = append(pages, pg)
		off += n
	}
	return pages, 0, nil
}

// oggAllEnded reports whether the last page of every serial number was EOS.
func oggAllEnded(ended map[uint32]bool) bool {
	for _, e := range ended {
		if !e {
			return false
		}
	}
	return true
}

// oggLinks assembles the packets of every link. A new beginning-of-stream page
// for a serial number is a new link, and is allowed only after the previous
// link of that serial has ended with its EOS page.
func oggLinks(j *job, pages []oggPage) ([]*oggLink, error) {
	var links []*oggLink
	open := map[uint32]*oggLink{}      // link in progress, per serial number
	partial := map[uint32]*oggPacket{} // packet continued onto the next page
	for pi, pg := range pages {
		if err := j.tick(); err != nil {
			return nil, err
		}
		l := open[pg.serial]
		if pg.flags&oggFlagBOS != 0 {
			if l != nil {
				return nil, fmt.Errorf("%w: a new link starts before serial %d has ended", ErrMalformed, pg.serial)
			}
			l = &oggLink{serial: pg.serial, first: pi}
			links = append(links, l)
			open[pg.serial] = l
		} else if l == nil {
			return nil, fmt.Errorf("%w: page without a beginning-of-stream page", ErrMalformed)
		}
		p := partial[pg.serial]
		cont := pg.flags&oggFlagCont != 0
		if cont && p == nil {
			return nil, fmt.Errorf("%w: page continues a packet that is not there", ErrMalformed)
		}
		if !cont && p != nil {
			return nil, fmt.Errorf("%w: packet left unfinished before a new page", ErrMalformed)
		}
		pos := 0
		for si, seg := range pg.segs {
			if p == nil {
				p = &oggPacket{page: pi, seg0: si}
			}
			p.data = append(p.data, pg.body[pos:pos+int(seg)]...)
			pos += int(seg)
			if seg < oggMaxSeg {
				p.endPage = pi
				p.seg1 = si
				l.packets = append(l.packets, *p)
				p = nil
			}
		}
		if p != nil {
			partial[pg.serial] = p
		} else {
			delete(partial, pg.serial)
		}
		if pg.flags&oggFlagEOS != 0 {
			if partial[pg.serial] != nil {
				return nil, fmt.Errorf("%w: a packet runs past the end of its stream", ErrMalformed)
			}
			delete(open, pg.serial)
		}
	}
	if len(open) > 0 || len(partial) > 0 {
		return nil, fmt.Errorf("%w: a stream ends without its end-of-stream page", ErrMalformed)
	}
	return links, nil
}

// oggLacing returns the lacing values of a packet of n bytes. The last value is
// always below 255, so it marks the end of the packet.
func oggLacing(n int) []byte {
	var segs []byte
	for n >= oggMaxSeg {
		segs = append(segs, oggMaxSeg)
		n -= oggMaxSeg
	}
	return append(segs, byte(n))
}

// oggCodec names the codec from the first packet of a link, or returns "".
func oggCodec(first []byte) string {
	switch {
	case bytes.HasPrefix(first, []byte("\x01vorbis")):
		return "vorbis"
	case bytes.HasPrefix(first, []byte("OpusHead")):
		return "opus"
	case bytes.HasPrefix(first, []byte("Speex   ")):
		return "speex"
	case bytes.HasPrefix(first, []byte("\x80theora")):
		return "theora"
	case len(first) >= 13 && bytes.HasPrefix(first, []byte("\x7fFLAC")) && string(first[9:13]) == "fLaC":
		return "flac"
	case string(first) == "fLaC":
		return "flacold" // FLAC-in-Ogg before the mapping packet: one block per packet
	}
	return ""
}

// oggHeaderCount is the number of packets at the start of a link that are
// headers. For FLAC it is the mapping packet plus the header count it declares.
// For the old FLAC layout the headers end with the packet whose block has the
// last-block flag set.
func oggHeaderCount(codec string, packets []oggPacket) (int, error) {
	switch codec {
	case "vorbis", "theora":
		return 3, nil
	case "flac":
		return 1 + int(binary.BigEndian.Uint16(packets[0].data[7:9])), nil
	case "flacold":
		for i := 1; i < len(packets); i++ {
			if len(packets[i].data) < 4 {
				return 0, fmt.Errorf("%w: Ogg FLAC metadata packet is too short", ErrMalformed)
			}
			if packets[i].data[0]&0x80 != 0 {
				return i + 1, nil
			}
		}
		return 0, fmt.Errorf("%w: Ogg FLAC stream ends inside its metadata", ErrMalformed)
	}
	return 2, nil // opus, speex
}

// oggCommentLayout gives the bytes before the comment list and whether the
// packet ends with a framing bit (Vorbis only).
func oggCommentLayout(codec string) (prefix string, framed bool) {
	switch codec {
	case "vorbis":
		return "\x03vorbis", true
	case "opus":
		return "OpusTags", false
	case "theora":
		return "\x81theora", false
	}
	return "", false // speex: the comment packet has no prefix
}

// oggParseComments reads the vendor string and comment list of a comment
// packet. Opus allows bytes after the list (RFC 7845); they are counted and
// dropped. Other codecs must end exactly at the list.
func oggParseComments(p []byte, prefix string, framed, allowTrailing bool) (vendor string, comments, trailing int, err error) {
	if !bytes.HasPrefix(p, []byte(prefix)) {
		return "", 0, 0, fmt.Errorf("%w: comment packet has the wrong header", ErrMalformed)
	}
	pos := len(prefix)
	readU32 := func() (uint32, bool) {
		if pos+4 > len(p) {
			return 0, false
		}
		v := binary.LittleEndian.Uint32(p[pos:])
		pos += 4
		return v, true
	}
	n, ok := readU32()
	if !ok || uint64(n) > uint64(len(p)-pos) {
		return "", 0, 0, fmt.Errorf("%w: comment vendor string runs past the packet", ErrMalformed)
	}
	vendor = string(p[pos : pos+int(n)])
	pos += int(n)
	count, ok := readU32()
	if !ok {
		return "", 0, 0, fmt.Errorf("%w: comment count is missing", ErrMalformed)
	}
	for i := uint32(0); i < count; i++ {
		l, ok := readU32()
		if !ok || uint64(l) > uint64(len(p)-pos) {
			return "", 0, 0, fmt.Errorf("%w: comment runs past the packet", ErrMalformed)
		}
		pos += int(l)
	}
	if framed {
		// The framing bit follows the list. Muxers may pad after it with zero
		// bytes (seen in Lavf output); those bytes are not part of the list.
		if pos >= len(p) || p[pos] != 1 {
			return "", 0, 0, fmt.Errorf("%w: Vorbis comment packet has no framing bit", ErrMalformed)
		}
		return vendor, int(count), len(p) - pos - 1, nil
	}
	if pos != len(p) && !allowTrailing {
		return "", 0, 0, fmt.Errorf("%w: comment packet has extra bytes", ErrMalformed)
	}
	return vendor, int(count), len(p) - pos, nil
}

// oggEmptyComments builds the replacement comment packet: the same header, the
// neutral vendor string and no comments.
func oggEmptyComments(prefix string, framed bool) []byte {
	out := []byte(prefix)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(oggVendor)))
	out = append(out, oggVendor...)
	out = binary.LittleEndian.AppendUint32(out, 0)
	if framed {
		out = append(out, 1)
	}
	return out
}

// oggRewriteHeaders returns the new header packets of a link. The comment
// packet is replaced; for FLAC, metadata blocks are filtered by the FLAC policy.
func oggRewriteHeaders(j *job, codec string, hdr []oggPacket) ([][]byte, error) {
	switch codec {
	case "flac":
		return oggRewriteFLACHeaders(j, hdr)
	case "flacold":
		return oggRewriteFLACOld(j, hdr)
	}
	prefix, framed := oggCommentLayout(codec)
	vendor, comments, trailing, err := oggParseComments(hdr[1].data, prefix, framed, codec == "opus")
	if err != nil {
		return nil, err
	}
	j.remove(KindComment, "Ogg comment packet", comments)
	if vendor != oggVendor {
		j.remove(KindEncoder, "encoder name in Ogg comment packet", 1)
	}
	if trailing > 0 {
		j.remove(KindTrailing, "bytes after the comment list", trailing)
	}
	out := make([][]byte, len(hdr))
	out[0] = hdr[0].data
	out[1] = oggEmptyComments(prefix, framed)
	for i := 2; i < len(hdr); i++ {
		out[i] = hdr[i].data
	}
	return out, nil
}

// oggRewriteFLACHeaders filters the metadata blocks of an Ogg FLAC link. The
// first packet holds the mapping header and STREAMINFO; each following packet
// holds one metadata block. Kept blocks are written one per packet, and the
// header count and last-block flags are set to match.
func oggRewriteFLACHeaders(j *job, hdr []oggPacket) ([][]byte, error) {
	p0 := append([]byte(nil), hdr[0].data...)
	if len(p0) < 13+4 || p0[13]&0x7F != flacStreamInfo {
		return nil, fmt.Errorf("%w: Ogg FLAC mapping packet has no STREAMINFO", ErrMalformed)
	}
	kept, keptTypes, err := oggFLACBlocks(j, hdr[1:])
	if err != nil {
		return nil, err
	}
	k := len(kept)
	binary.BigEndian.PutUint16(p0[7:9], uint16(k))
	// The mapping packet's STREAMINFO is never the last block: the header count
	// in bytes 7-8 says where the headers end, and ffmpeg rejects the flag here.
	p0[13] &^= 0x80
	out := [][]byte{p0}
	return append(out, oggFLACPackets(kept, keptTypes)...), nil
}

// oggRewriteFLACOld filters the header packets of the old Ogg FLAC layout. The
// first packet is the bare "fLaC" marker, and every packet is one metadata
// block, STREAMINFO first. The marker is kept as it is.
func oggRewriteFLACOld(j *job, hdr []oggPacket) ([][]byte, error) {
	if len(hdr) < 2 {
		return nil, fmt.Errorf("%w: Ogg FLAC stream has no STREAMINFO", ErrMalformed)
	}
	si := hdr[1].data
	if len(si) < 4 || si[0]&0x7F != flacStreamInfo || 4+int(be24(si[1:4])) != len(si) {
		return nil, fmt.Errorf("%w: Ogg FLAC stream does not start with STREAMINFO", ErrMalformed)
	}
	flacKeepBlock(j, flacStreamInfo, si[4:])
	kept, keptTypes, err := oggFLACBlocks(j, hdr[2:])
	if err != nil {
		return nil, err
	}
	kept = append([][]byte{si[4:]}, kept...)
	keptTypes = append([]byte{flacStreamInfo}, keptTypes...)
	out := [][]byte{append([]byte(nil), hdr[0].data...)}
	return append(out, oggFLACPackets(kept, keptTypes)...), nil
}

// oggFLACPackets writes kept blocks one per packet, with the last-block flag on
// the final one.
func oggFLACPackets(kept [][]byte, types []byte) [][]byte {
	var out [][]byte
	for i, body := range kept {
		blk := []byte{types[i] | lastFlag(i == len(kept)-1), byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
		out = append(out, append(blk, body...))
	}
	return out
}

// oggFLACBlocks applies the FLAC metadata policy to header packets that each
// hold one block. It returns the kept block bodies and their types.
func oggFLACBlocks(j *job, hdr []oggPacket) ([][]byte, []byte, error) {
	var kept [][]byte
	var keptTypes []byte
	for _, h := range hdr {
		d := h.data
		if len(d) < 4 {
			return nil, nil, fmt.Errorf("%w: Ogg FLAC metadata packet is too short", ErrMalformed)
		}
		typ := int(d[0] & 0x7F)
		if typ == flacStreamInfo {
			return nil, nil, fmt.Errorf("%w: Ogg FLAC has a second STREAMINFO", ErrMalformed)
		}
		if n := int(be24(d[1:4])); 4+n != len(d) {
			return nil, nil, fmt.Errorf("%w: Ogg FLAC metadata packet has the wrong length", ErrMalformed)
		}
		if body, ok := flacKeepBlock(j, typ, d[4:]); ok {
			kept = append(kept, body)
			keptTypes = append(keptTypes, byte(typ))
		}
	}
	return kept, keptTypes, nil
}

// lastFlag is the FLAC last-metadata-block bit (0x80) when set is true.
func lastFlag(set bool) byte {
	if set {
		return 0x80
	}
	return 0
}

// oggPaginate lays packets out as pages with granule 0. The first packet
// stands alone on its page. A packet longer than a page's 255 segments goes on
// to the next page, which is then marked as a continuation.
func oggPaginate(packets [][]byte) []oggPage {
	var out []oggPage
	var segs, body []byte
	var pageCont, carry bool
	flush := func() {
		if len(segs) == 0 {
			return
		}
		var flags byte
		if pageCont {
			flags |= oggFlagCont
		}
		out = append(out, oggPage{flags: flags, segs: segs, body: body})
		segs, body = nil, nil
	}
	for pi, p := range packets {
		lacing := oggLacing(len(p))
		li, off := 0, 0
		for li < len(lacing) {
			if len(segs) == oggMaxSeg {
				flush()
			}
			if len(segs) == 0 {
				pageCont = carry
			}
			take := oggMaxSeg - len(segs)
			if rest := len(lacing) - li; rest < take {
				take = rest
			}
			n := 0
			for _, s := range lacing[li : li+take] {
				n += int(s)
			}
			segs = append(segs, lacing[li:li+take]...)
			body = append(body, p[off:off+n]...)
			off += n
			li += take
			carry = li < len(lacing)
		}
		if pi == 0 {
			flush()
		}
	}
	flush()
	return out
}

// cleanOgg rewrites an Ogg file. Every link must be one of the supported codecs.
func cleanOgg(j *job, data []byte) ([]byte, error) {
	pages, trailing, err := oggReadPages(j, data)
	if err != nil {
		return nil, err
	}
	links, err := oggLinks(j, pages)
	if err != nil {
		return nil, err
	}
	if trailing > 0 {
		j.remove(KindTrailing, "bytes after the last Ogg page", trailing)
	}
	newSerial := map[uint32]uint32{} // old serial -> new serial, in order of appearance
	replace := map[int][]oggPage{}   // page index -> pages that replace it
	var front []oggPage              // BOS pages, emitted before everything else
	seen := map[uint32]bool{}
	for _, l := range links {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if len(l.packets) == 0 {
			return nil, fmt.Errorf("%w: Ogg stream without packets", ErrMalformed)
		}
		codec := oggCodec(l.packets[0].data)
		if codec == "" {
			return nil, fmt.Errorf("%w: Ogg stream with an unrecognised first packet", ErrUnsupported)
		}
		if _, ok := newSerial[l.serial]; !ok {
			newSerial[l.serial] = uint32(len(newSerial) + 1)
		}
		h, err := oggHeaderCount(codec, l.packets)
		if err != nil {
			return nil, err
		}
		if len(l.packets) < h {
			return nil, fmt.Errorf("%w: Ogg stream ends inside its headers", ErrMalformed)
		}
		hdr, err := oggRewriteHeaders(j, codec, l.packets[:h])
		if err != nil {
			return nil, err
		}
		hpages := oggPaginate(hdr)
		if len(hpages) == 0 {
			return nil, fmt.Errorf("%w: Ogg headers produced no pages", ErrMalformed)
		}
		for i := range hpages {
			hpages[i].serial = l.serial
		}
		hpages[0].flags |= oggFlagBOS
		// The last header packet ends on page last. Its page keeps whatever
		// follows the header packet: audio, the EOS flag and the granule.
		last := l.packets[h-1]
		pg := pages[last.endPage]
		var tail []oggPage
		off := 0
		for _, s := range pg.segs[:last.seg1+1] {
			off += int(s)
		}
		if rest := pg.segs[last.seg1+1:]; len(rest) > 0 || pg.flags&oggFlagEOS != 0 || pg.granule != 0 {
			tail = []oggPage{{
				flags:   pg.flags &^ (oggFlagBOS | oggFlagCont),
				granule: pg.granule,
				serial:  l.serial,
				segs:    append([]byte(nil), rest...),
				body:    append([]byte(nil), pg.body[off:]...),
			}}
		}
		// RFC 3533 requires the BOS pages of the first links to precede other
		// pages, so the first link of each serial number goes to the front. A
		// chained link starts after the previous link's EOS and stays in place.
		if !seen[l.serial] {
			seen[l.serial] = true
			front = append(front, hpages[0])
			hpages = hpages[1:]
		}
		if last.endPage == l.first {
			replace[l.first] = append(hpages, tail...)
			continue
		}
		replace[l.first] = hpages
		for i := l.first + 1; i < last.endPage; i++ {
			if pages[i].serial == l.serial {
				replace[i] = nil
			}
		}
		replace[last.endPage] = tail
	}
	var out []byte
	seqs := map[uint32]uint32{}
	for _, q := range front {
		ns := newSerial[q.serial]
		q.seq = seqs[ns]
		seqs[ns]++
		out = oggEncodePage(out, q, ns)
	}
	for i, pg := range pages {
		list, ok := replace[i]
		if !ok {
			list = []oggPage{pg}
		}
		for _, q := range list {
			ns := newSerial[q.serial]
			q.seq = seqs[ns]
			seqs[ns]++
			out = oggEncodePage(out, q, ns)
		}
	}
	j.keep(KindStructure, "Ogg pages, granule positions and audio packets", len(pages))
	return out, nil
}

// oggEncodePage appends one page with the given serial number and its checksum.
func oggEncodePage(out []byte, pg oggPage, serial uint32) []byte {
	start := len(out)
	out = append(out, "OggS"...)
	out = append(out, 0, pg.flags)
	out = binary.LittleEndian.AppendUint64(out, pg.granule)
	out = binary.LittleEndian.AppendUint32(out, serial)
	out = binary.LittleEndian.AppendUint32(out, pg.seq)
	out = append(out, 0, 0, 0, 0)
	out = append(out, byte(len(pg.segs)))
	out = append(out, pg.segs...)
	out = append(out, pg.body...)
	binary.LittleEndian.PutUint32(out[start+22:], oggCRC(out[start:]))
	return out
}

// detectOgg accepts the file only if every link is one of the supported codecs.
func detectOgg(j *job, data []byte) (Format, error) {
	pages, _, err := oggReadPages(j, data)
	if err != nil {
		return "", err
	}
	links, err := oggLinks(j, pages)
	if err != nil {
		return "", err
	}
	for _, l := range links {
		if len(l.packets) == 0 || oggCodec(l.packets[0].data) == "" {
			return "", fmt.Errorf("%w: Ogg stream with an unrecognised first packet", ErrUnsupported)
		}
	}
	return FormatOGG, nil
}
