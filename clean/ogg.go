package clean

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// Ogg (RFC 3533) files are a run of pages. Each page belongs to one logical
// stream named by its serial number and holds the lacing segments of one or
// more packets. Vorbis, Opus, Speex and Theora streams carry their comments in
// the second packet of the stream.
//
// cleanOgg keeps every page where it is: the granule position, sequence number
// and flags are unchanged. It changes three things: the serial number of each
// stream (replaced by its order of appearance), the comment packet (replaced by
// an empty comment list with a neutral vendor string), and the CRC of each page
// it touches. A comment packet that spans two pages is refused, because
// re-laying two pages could move audio packets.

const (
	oggHeaderLen = 27
	oggFlagCont  = 0x01
	oggFlagBOS   = 0x02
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

// oggPage is one page of the file. segs and body are copies, so they can be
// changed without touching the input.
type oggPage struct {
	flags   byte
	granule uint64
	serial  uint32
	seq     uint32
	segs    []byte
	body    []byte
}

// oggPacket locates one packet: the page and segment where it starts and the
// segment where it ends. data is its assembled payload.
type oggPacket struct {
	serial     uint32
	index      int // packet number within its stream, from 0
	page, seg0 int
	endPage    int
	seg1       int
	data       []byte
}

// oggReadPages splits the file into pages and checks each page's CRC. Bytes
// between or after pages are an error: they could hold data the parser cannot
// see.
func oggReadPages(j *job, data []byte) ([]oggPage, error) {
	var pages []oggPage
	for off := 0; off < len(data); {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if len(data)-off < oggHeaderLen || string(data[off:off+4]) != "OggS" {
			return nil, fmt.Errorf("%w: bytes between Ogg pages", ErrMalformed)
		}
		if data[off+4] != 0 {
			return nil, fmt.Errorf("%w: Ogg stream structure version %d", ErrUnsupported, data[off+4])
		}
		n := int(data[off+26])
		if off+oggHeaderLen+n > len(data) {
			return nil, fmt.Errorf("%w: Ogg segment table runs past the file", ErrMalformed)
		}
		segs := data[off+oggHeaderLen : off+oggHeaderLen+n]
		bodyLen := 0
		for _, s := range segs {
			bodyLen += int(s)
		}
		end := off + oggHeaderLen + n + bodyLen
		if end > len(data) {
			return nil, fmt.Errorf("%w: Ogg page body runs past the file", ErrMalformed)
		}
		page := data[off:end]
		probe := append([]byte(nil), page...)
		for i := 22; i < 26; i++ {
			probe[i] = 0
		}
		if oggCRC(probe) != binary.LittleEndian.Uint32(page[22:]) {
			return nil, fmt.Errorf("%w: Ogg page checksum does not match", ErrMalformed)
		}
		pages = append(pages, oggPage{
			flags:   page[5],
			granule: binary.LittleEndian.Uint64(page[6:]),
			serial:  binary.LittleEndian.Uint32(page[14:]),
			seq:     binary.LittleEndian.Uint32(page[18:]),
			segs:    append([]byte(nil), segs...),
			body:    append([]byte(nil), page[oggHeaderLen+n:]...),
		})
		off = end
	}
	return pages, nil
}

// oggPackets assembles the packets of every stream. Each stream must start with
// a beginning-of-stream page, and its last packet must be complete.
func oggPackets(j *job, pages []oggPage) ([]oggPacket, error) {
	var out []oggPacket
	open := map[uint32]*oggPacket{}
	count := map[uint32]int{}
	started := map[uint32]bool{}
	for pi, pg := range pages {
		cont := pg.flags&oggFlagCont != 0
		p := open[pg.serial]
		if cont && p == nil {
			return nil, fmt.Errorf("%w: page continues a packet that is not there", ErrMalformed)
		}
		if !cont && p != nil {
			return nil, fmt.Errorf("%w: packet left unfinished before a new page", ErrMalformed)
		}
		if !started[pg.serial] {
			if pg.flags&oggFlagBOS == 0 {
				return nil, fmt.Errorf("%w: stream does not start with a beginning-of-stream page", ErrMalformed)
			}
			started[pg.serial] = true
		} else if pg.flags&oggFlagBOS != 0 {
			return nil, fmt.Errorf("%w: serial number %d is used by two streams", ErrUnsupported, pg.serial)
		}
		pos := 0
		for si, seg := range pg.segs {
			if p == nil {
				p = &oggPacket{serial: pg.serial, index: count[pg.serial], page: pi, seg0: si}
				count[pg.serial]++
				open[pg.serial] = p
			}
			p.data = append(p.data, pg.body[pos:pos+int(seg)]...)
			pos += int(seg)
			if seg < oggMaxSeg {
				p.endPage = pi
				p.seg1 = si
				out = append(out, *p)
				delete(open, pg.serial)
				p = nil
			}
		}
	}
	if len(open) > 0 {
		return nil, fmt.Errorf("%w: a stream ends inside a packet", ErrMalformed)
	}
	return out, nil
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

// oggCodec names the codec from the first packet of a stream, or returns "".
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
	}
	return ""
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
// packet, and returns the vendor string and the number of comments.
func oggParseComments(p []byte, prefix string, framed bool) (string, int, error) {
	if !bytes.HasPrefix(p, []byte(prefix)) {
		return "", 0, fmt.Errorf("%w: comment packet has the wrong header", ErrMalformed)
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
		return "", 0, fmt.Errorf("%w: comment vendor string runs past the packet", ErrMalformed)
	}
	vendor := string(p[pos : pos+int(n)])
	pos += int(n)
	count, ok := readU32()
	if !ok {
		return "", 0, fmt.Errorf("%w: comment count is missing", ErrMalformed)
	}
	for i := uint32(0); i < count; i++ {
		l, ok := readU32()
		if !ok || uint64(l) > uint64(len(p)-pos) {
			return "", 0, fmt.Errorf("%w: comment runs past the packet", ErrMalformed)
		}
		pos += int(l)
	}
	if framed && (pos != len(p)-1 || p[pos] != 1) {
		return "", 0, fmt.Errorf("%w: Vorbis comment packet has no framing bit", ErrMalformed)
	}
	if !framed && pos != len(p) {
		return "", 0, fmt.Errorf("%w: comment packet has extra bytes", ErrMalformed)
	}
	return vendor, int(count), nil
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

// cleanOgg rewrites an Ogg file whose streams are Vorbis, Opus, Speex or Theora.
func cleanOgg(j *job, data []byte) ([]byte, error) {
	pages, err := oggReadPages(j, data)
	if err != nil {
		return nil, err
	}
	packets, err := oggPackets(j, pages)
	if err != nil {
		return nil, err
	}
	serials := map[uint32]uint32{} // old serial -> new serial, in order of appearance
	codecs := map[uint32]string{}
	for _, p := range packets {
		if p.index != 0 {
			continue
		}
		codec := oggCodec(p.data)
		if codec == "" {
			return nil, fmt.Errorf("%w: Ogg stream with an unrecognised first packet", ErrUnsupported)
		}
		serials[p.serial] = uint32(len(serials) + 1)
		codecs[p.serial] = codec
	}
	for _, p := range packets {
		if p.index != 1 {
			continue
		}
		prefix, framed := oggCommentLayout(codecs[p.serial])
		if p.page != p.endPage {
			return nil, fmt.Errorf("%w: Ogg comment packet spans two pages", ErrUnsupported)
		}
		vendor, comments, err := oggParseComments(p.data, prefix, framed)
		if err != nil {
			return nil, err
		}
		j.remove(KindComment, "Ogg comment packet", comments)
		if vendor != oggVendor {
			j.remove(KindEncoder, "encoder name in Ogg comment packet", 1)
		}
		if err := oggReplacePacket(&pages[p.page], p.seg0, p.seg1, oggEmptyComments(prefix, framed)); err != nil {
			return nil, err
		}
	}
	var out []byte
	for _, pg := range pages {
		out = oggEncodePage(out, pg, serials[pg.serial])
	}
	j.keep(KindStructure, "Ogg pages, granule positions and audio packets", len(pages))
	return out, nil
}

// oggReplacePacket swaps the packet in segments seg0..seg1 of page pg for payload.
func oggReplacePacket(pg *oggPage, seg0, seg1 int, payload []byte) error {
	off, length := 0, 0
	for i, s := range pg.segs {
		if i < seg0 {
			off += int(s)
		}
		if i >= seg0 && i <= seg1 {
			length += int(s)
		}
	}
	segs := oggLacing(len(payload))
	if len(pg.segs)-(seg1-seg0+1)+len(segs) > oggMaxSeg {
		return fmt.Errorf("%w: Ogg page has no room for the rewritten comment packet", ErrUnsupported)
	}
	newSegs := append(append(append([]byte(nil), pg.segs[:seg0]...), segs...), pg.segs[seg1+1:]...)
	newBody := append(append(append([]byte(nil), pg.body[:off]...), payload...), pg.body[off+length:]...)
	pg.segs = newSegs
	pg.body = newBody
	return nil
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

// detectOgg accepts the file only if every stream is one of the supported codecs.
func detectOgg(j *job, data []byte) (Format, error) {
	pages, err := oggReadPages(j, data)
	if err != nil {
		return "", err
	}
	packets, err := oggPackets(j, pages)
	if err != nil {
		return "", err
	}
	for _, p := range packets {
		if p.index == 0 && oggCodec(p.data) == "" {
			return "", fmt.Errorf("%w: Ogg stream with an unrecognised first packet", ErrUnsupported)
		}
	}
	return FormatOGG, nil
}
